package filebrowser

import "errors"

// asError wraps errors.As so the assertions in this package read as one line.
// Generics keep the target concrete, which errors.As requires anyway.
func asError[T error](err error, target *T) bool { return errors.As(err, target) }
