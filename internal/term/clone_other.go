//go:build !darwin

package term

import "errors"

// cloneFile is not offered here: Seed copies instead.
func cloneFile(string, string) error { return errors.ErrUnsupported }
