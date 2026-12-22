//go:build !windows

package native

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// ownerSite reads the site user from the owner of the site folder.
func ownerSite(folder string) (Site, error) {
	info, err := os.Stat(folder)
	if err != nil {
		return Site{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Site{}, errors.New("cannot read the owner of the site folder")
	}
	u, err := user.LookupId(strconv.FormatUint(uint64(stat.Uid), 10))
	if err != nil {
		return Site{}, fmt.Errorf("the owner of %s is not a site user: %w", folder, err)
	}
	m := siteUser.FindStringSubmatch(u.Username)
	if m == nil {
		return Site{}, fmt.Errorf("the owner of %s is %s, not a site user", folder, u.Username)
	}
	id, _ := strconv.Atoi(m[1])
	return Site{Dir: folder, User: u.Username, ID: id}, nil
}
