//go:build windows

package native

import "errors"

// ownerSite: a native server is Linux.
func ownerSite(string) (Site, error) { return Site{}, errors.New("native servers run Linux") }
