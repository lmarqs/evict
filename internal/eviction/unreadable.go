package eviction

import "fmt"

// UnreadableError says which directories a scan could not read. The sizes that come with it leave them out.
type UnreadableError struct {
	Dir   string // the first one
	More  int    // how many others
	Whole bool   // Dir is the cache itself, so nothing was measured
	Err   error  // why Dir cannot be read, such as syscall.EACCES
}

func (e UnreadableError) Error() string {
	switch {
	case e.Whole:
		return fmt.Sprintf("cannot read %s: %v", e.Dir, e.Err)
	case e.More > 0:
		return fmt.Sprintf("cannot read %s and %d more: %v; their sizes are not counted", e.Dir, e.More, e.Err)
	default:
		return fmt.Sprintf("cannot read %s: %v; its size is not counted", e.Dir, e.Err)
	}
}

func (e UnreadableError) Unwrap() error { return e.Err }
