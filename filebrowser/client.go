// Package filebrowser is a client for the FileBrowser Quantum REST API.
//
// The route table and every wire shape here were read from the server's own
// source at tag v1.5.0-stable, not from the published documentation, which is
// stale in ways that matter: it lists /api/search for what is really
// /api/tools/search, and it describes uploads as multipart form data when the
// handler copies the raw request body.
package filebrowser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// apiPrefix is where the server mounts its authenticated API mux.
const apiPrefix = "/api"

// Client talks to one FileBrowser Quantum server as one API token, addressing one
// source. Every request it makes is built by newRequest and sends the token in
// the Authorization header.
type Client struct {
	baseURL string
	token   string
	source  string
	http    *http.Client
}

// Options configures New.
type Options struct {
	// BaseURL is the server's root, without the /api prefix. A trailing slash
	// is trimmed.
	BaseURL string
	// Token is a FileBrowser API token, minted in the web UI.
	Token string
	// Source names which of Quantum's configured sources to address. Every
	// resource route requires it, so it is held on the client rather than
	// threaded through each call.
	Source string
	// SendTokenOverPlainHTTP lets an http:// BaseURL on another host through.
	// Every request carries the token, so such a URL sends it in cleartext. A
	// File Browser on a network serves plain HTTP unless it is given a
	// certificate, and this is how its user accepts that.
	SendTokenOverPlainHTTP bool
}

// ErrTokenOverPlainHTTP is New refusing an http:// BaseURL whose host is not
// this machine, with SendTokenOverPlainHTTP unset. Callers test for it with
// errors.Is, so they can name the setting that opts in.
var ErrTokenOverPlainHTTP = errors.New("the API token would cross the network in cleartext")

// New returns a Client for opts. It refuses an empty BaseURL and one without an
// http or https scheme, and makes no request: a bad token surfaces on the first
// call. An http:// BaseURL is refused with ErrTokenOverPlainHTTP unless its host
// is loopback or opts.SendTokenOverPlainHTTP is set.
func New(opts Options) (*Client, error) {
	base := strings.TrimRight(opts.BaseURL, "/")
	if base == "" {
		return nil, fmt.Errorf("no server URL")
	}
	parsed, err := url.Parse(base)
	if err != nil {
		return nil, fmt.Errorf("invalid server URL %q: %w", opts.BaseURL, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("server URL %q needs an http or https scheme", opts.BaseURL)
	}
	if parsed.Scheme == "http" && !opts.SendTokenOverPlainHTTP && !isLoopbackHost(parsed.Hostname()) {
		return nil, fmt.Errorf("server URL %s is not https: %w", base, ErrTokenOverPlainHTTP)
	}

	return &Client{
		baseURL: base,
		token:   opts.Token,
		source:  opts.Source,
		// Deliberately no client-level timeout. It would apply to the whole
		// exchange, body included, and kill a legitimate multi-minute upload of a
		// large file — which is the case this tool exists for. Deadlines come from
		// the per-call context instead, so `--timeout` bounds a transfer and
		// nothing bounds it by default.
		//
		// The transport is a clone so each Client owns its connection pool. On the
		// shared http.DefaultTransport, any other code in the process calling
		// CloseIdleConnections (httptest.Server.Close does) can break a chunk
		// upload that is mid-flight.
		http: &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()},
	}, nil
}

// isLoopbackHost reports whether a URL's host names this machine, so a request
// to it never crosses a network.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// BaseURL reports the root of the server this client talks to.
func (c *Client) BaseURL() string { return c.baseURL }

// Source reports the source this client addresses.
func (c *Client) Source() string { return c.source }

// ServerKey is the one spelling of a server's URL that anything stored per
// server is kept under. A trailing slash or a differently-cased host names the
// same server, so neither may strand what was stored under the other.
func ServerKey(serverURL string) string {
	return strings.ToLower(strings.TrimRight(serverURL, "/"))
}

// LocationKey identifies one path on one source of one server, for anything
// stored per remote path. All three matter: the same path names a different file
// under another source or on another server, and either can change between two
// invocations a second apart.
func LocationKey(serverURL, source, remotePath string) string {
	return ServerKey(serverURL) + "\x00" + source + "\x00" + remotePath
}

// APIError carries the status and the server's own message. FileBrowser only
// writes a JSON body when a handler returns an error value; several paths return
// a bare status (the 409 on an upload that would overwrite, for one), so the
// message is often empty and the status has to carry the meaning.
type APIError struct {
	Status  int
	Method  string
	Path    string
	Message string

	// Resource is the path on the server the request was about, which Path is
	// not: Path is the route, and every resource route is one of a handful
	// (`/resources`, `/resources/download`) with the caller's path in the query.
	//
	// A not-found has to name what was missing, and on this API the server
	// usually cannot. FileBrowser writes a JSON body only when a handler returns
	// an error value, so a 404 often arrives bare. The request knows, so the
	// error carries it.
	//
	// Empty when the route is not about one resource — a health check, or a
	// download of several files at once.
	Resource string
}

// Error names the method, route and status, with the server's message when it
// sent one and the status text when it did not.
func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s %s: %d %s", e.Method, e.Path, e.Status, e.Message)
	}
	return fmt.Sprintf("%s %s: %d %s", e.Method, e.Path, e.Status, http.StatusText(e.Status))
}

func statusIs(err error, status int) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.Status == status
}

// IsNotFound reports whether err is the server saying the path does not exist.
func IsNotFound(err error) bool { return statusIs(err, http.StatusNotFound) }

// IsConflict reports whether err is the server refusing to overwrite. Callers
// turn this into the advice to pass --override rather than surfacing a 409.
func IsConflict(err error) bool { return statusIs(err, http.StatusConflict) }

// IsBadRequest reports whether the server rejected the request itself. Worth a
// helper because Quantum uses it where a 404 would be expected: a share hash it
// cannot find is a 400, since the lookup fails before the handler decides
// anything is missing.
func IsBadRequest(err error) bool { return statusIs(err, http.StatusBadRequest) }

// IsUnauthorized reports whether the server rejected the token, which it says
// with a 401. For a long-lived API token that almost always means it expired and
// needs re-minting. A 403 is not this: the server accepted the token and refused
// the action, for one of the reasons IsMissingPermission sorts out.
func IsUnauthorized(err error) bool { return statusIs(err, http.StatusUnauthorized) }

// IsMissingPermission reports whether the server accepted the token and refused
// the action because the account lacks a permission.
//
// The status alone cannot say that. Quantum answers 403 for several unrelated
// things — a missing permission, a private source, a path that does not exist —
// and only the permission check comes from the middleware, which returns the
// status with no error value and so writes no body at all. An empty message on a
// 403 is therefore the tell, and it is exact rather than a heuristic: every
// handler that returns 403 itself returns an error to go with it.
func IsMissingPermission(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.Status == http.StatusForbidden && apiErr.Message == ""
}

// newRequest builds an authenticated request. The token travels only in the
// Authorization header: the server also accepts ?auth=<token>, but a query
// string is recorded in a reverse proxy's access log.
func (c *Client) newRequest(ctx context.Context, method, path string, query url.Values, body io.Reader) (*http.Request, error) {
	full := c.baseURL + apiPrefix + path
	if len(query) > 0 {
		full += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, full, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	return req, nil
}

// do issues a request and decodes a JSON response into out, which may be nil.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}

	req, err := c.newRequest(ctx, method, path, query, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if err := responseError(resp, method, path, query); err != nil {
		return err
	}
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if out == nil || len(payload) == 0 {
		return nil
	}
	return json.Unmarshal(payload, out)
}

// maxErrorBody bounds how much of a refusal's body is read. The server's error
// envelope is a sentence, so anything longer is a proxy's error page.
const maxErrorBody = 4096

// responseError is the [APIError] for a response that refused its request, or
// nil for one that did not, whose body it leaves unread. Every request path
// calls it, so a status, message and resource mean the same thing on each.
//
// method, path and query are the ones handed to newRequest. The route in
// resp.Request also carries the server's base path and the API prefix.
//
// A body that cannot be read returns the read error. Left empty instead, it
// would turn a 403 into the one IsMissingPermission reads as a missing
// permission.
func responseError(resp *http.Response, method, path string, query url.Values) error {
	if resp.StatusCode < 400 {
		return nil
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if err != nil {
		return err
	}
	return &APIError{
		Status:   resp.StatusCode,
		Method:   method,
		Path:     path,
		Message:  errorMessage(payload),
		Resource: resourceOf(query),
	}
}

// errorMessage pulls the message out of FileBrowser's error envelope, falling
// back to the raw body for the handful of routes that answer in plain text.
func errorMessage(payload []byte) string {
	var envelope struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(payload, &envelope); err == nil && envelope.Message != "" {
		return envelope.Message
	}
	text := strings.TrimSpace(string(payload))
	if len(text) > 200 {
		return text[:200] + "…"
	}
	return text
}

// query returns the base query parameters every resource route needs.
func (c *Client) query(path string) url.Values {
	return url.Values{"path": []string{path}, "source": []string{c.source}}
}

// resourceOf returns the single path on the server a request concerned, for
// [APIError.Resource].
//
// Resource routes carry it as `path`; the download route carries one or more as
// `file`. Several files is not one subject, so it answers empty rather than
// picking the first — a not-found naming one of three requested paths is worse
// than one naming none, because it reads as a claim about that path.
func resourceOf(query url.Values) string {
	if path := query.Get("path"); path != "" {
		return path
	}
	if files := query["file"]; len(files) == 1 {
		return files[0]
	}
	return ""
}
