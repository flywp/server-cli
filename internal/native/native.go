// Package native runs the fly commands on a native server: a server that runs
// each WordPress site with its own Linux user site_<id>, a PHP-FPM master in a
// systemd slice, and nginx on the host, with no Docker.
package native

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Root is the file system root. Tests point it at a temp folder.
var Root = "/"

// Home is the folder of the sites: /home/fly/<domain>.
var Home = "/home/fly"

// ErrNotAvailable is the answer for a Docker command on a native server.
var ErrNotAvailable = errors.New("not available on a native server")

// Site is one native site.
type Site struct {
	Dir  string // /home/fly/<domain>
	User string // site_<id>
	ID   int
}

func path(parts ...string) string { return filepath.Join(append([]string{Root}, parts...)...) }

// Detect tells whether this is a native server: the FlyWP nginx folder exists
// and Docker is not installed.
func Detect() bool {
	if _, err := os.Stat(path("etc/nginx/flywp")); err != nil {
		return false
	}
	_, err := exec.LookPath("docker")
	return err != nil
}

var siteUser = regexp.MustCompile(`^site_(\d+)$`)

// siteOf reads the site of a folder from its owner. Tests replace it.
var siteOf = ownerSite

// FindSite finds the site of a domain (the folder name, or an alias in the
// nginx vhost of a site), or else the site whose folder holds dir.
func FindSite(domain, dir string) (Site, error) {
	home := filepath.Clean(path(Home))
	if domain != "" {
		folder := filepath.Join(home, domain)
		if _, err := os.Stat(folder); err != nil {
			if aliased, ok := folderOfAlias(domain); ok {
				folder = aliased
			} else {
				return Site{}, fmt.Errorf("no native site for %s", domain)
			}
		}
		return siteOf(folder)
	}
	dir = filepath.Clean(dir)
	for d := dir; filepath.Dir(d) != d; d = filepath.Dir(d) {
		if filepath.Dir(d) == home {
			return siteOf(d)
		}
	}
	return Site{}, errors.New("you are not inside a site folder; run it from /home/fly/<domain> or give --domain")
}

// folderOfAlias reads the server_name lines of the native vhosts
// (/etc/nginx/sites-enabled/site_<id>.conf) and returns the folder of the site
// that serves the domain.
func folderOfAlias(domain string) (string, bool) {
	files, _ := filepath.Glob(path("etc/nginx/sites-enabled/site_*.conf"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var primary string
		found := false
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), ";")))
			if len(fields) < 2 || fields[0] != "server_name" {
				continue
			}
			if primary == "" {
				primary = fields[1]
			}
			for _, name := range fields[1:] {
				if name == domain {
					found = true
				}
			}
		}
		if found && primary != "" {
			return filepath.Join(path(Home), primary), true
		}
	}
	return "", false
}

// WPCommand runs WP-CLI as the site user with the PHP version of the site.
func (s Site) WPCommand(args []string) []string {
	return append([]string{"runuser", "-u", s.User, "--", "/usr/local/lib/flywp/sites/" + s.User + "/php", "/usr/local/bin/wp", "--path=" + filepath.Join(s.Dir, "app", "public")}, args...)
}

// RestartCommand reloads the PHP-FPM master of the site: running requests end,
// the workers start again with new code and settings.
func (s Site) RestartCommand() []string {
	return []string{"systemctl", "reload", fmt.Sprintf("flywp-site-%d-php.service", s.ID)}
}

// LogFiles are the nginx and PHP logs of the site.
func (s Site) LogFiles() []string {
	files, _ := filepath.Glob(filepath.Join(s.Dir, "logs", "nginx", "*.log"))
	return append(files, filepath.Join(s.Dir, "logs", "php", "error.log"))
}

// StatusUnits are the host services of a native server.
var StatusUnits = []string{"nginx", "mysql", "redis-server"}

// RequireRoot refuses a command that changes a site, when the caller is not root.
func RequireRoot(command string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("on a native server, run it as root: sudo fly %s", command)
	}
	return nil
}
