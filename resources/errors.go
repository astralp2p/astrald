package resources

import "errors"

var ErrNotFound = errors.New("not found")

// ErrNotLocal reports a resource name that reaches outside its root.
var ErrNotLocal = errors.New("name is not local")
