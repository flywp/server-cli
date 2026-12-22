// Package native runs the fly commands on a native server: a server that runs
// each WordPress site with its own Linux user site_<id>, a PHP-FPM master in a
// systemd slice, and nginx on the host, with no Docker.
package native

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
// and Docker is not installed (the same rule as the agent's runtime).
func Detect() bool {
	if _, err := os.Stat(path("etc/nginx/flywp")); err != nil {
		return false
	}
	_, err := os.Stat(path("usr/bin/dockerd"))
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

// folderOfAlias finds the site whose nginx vhost (/etc/nginx/sites-enabled/site_<id>.conf) serves
// the domain in a server_name line, and returns the home folder of that site user.
func folderOfAlias(domain string) (string, bool) {
	files, _ := filepath.Glob(path("etc/nginx/sites-enabled/site_*.conf"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(strings.TrimSuffix(strings.TrimSpace(line), ";"))
			if len(fields) < 2 || fields[0] != "server_name" || !slices.Contains(fields[1:], domain) {
				continue
			}
			if home, ok := homeOf(strings.TrimSuffix(filepath.Base(f), ".conf")); ok {
				return home, true
			}
		}
	}
	return "", false
}

// homeOf reads the home folder of a site user from /etc/passwd.
func homeOf(name string) (string, bool) {
	data, err := os.ReadFile(path("etc/passwd"))
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) >= 6 && fields[0] == name {
			return path(strings.TrimPrefix(fields[5], "/")), true
		}
	}
	return "", false
}

// WPCommand runs WP-CLI as the site user in the site slice, as the app does (Site::siteExec): the site
// limits hold and the agent counts it. A terminal gets its own pty (--pty), never root's: site code
// cannot type into the shell of the caller. Without a terminal the output goes through pipes.
func (s Site) WPCommand(args []string, terminal bool) []string {
	io := "--pipe"
	if terminal {
		io = "--pty"
	}
	return append(append(s.runAsSite(io), "wp", "--path="+filepath.Join(s.Dir, "app", "public")), args...)
}

// runAsSite is the systemd-run prefix that runs a command as the site user in its slice.
func (s Site) runAsSite(io string) []string {
	return []string{
		"systemd-run", "--quiet", io, "--wait", "--collect", "--expand-environment=no",
		fmt.Sprintf("--slice=flywp-site-%d.slice", s.ID),
		"--uid=" + s.User, "--gid=" + s.User,
		// Each site has its own /tmp. The folder of the server is shared, and holds files of other users.
		"--property=BindPaths=/var/lib/flywp/tmp/" + s.User + ":/tmp",
		"--working-directory=" + filepath.Join(s.Dir, "app"),
		"--setenv=HOME=" + s.Dir,
		"--setenv=PATH=/usr/local/lib/flywp/sites/" + s.User + ":/usr/local/bin:/usr/bin:/bin",
	}
}

// LogCommand follows the logs of the site as the site user: a link in the site's own logs folder
// cannot make root read another file.
func (s Site) LogCommand(lines string, follow bool) []string {
	command := append(s.runAsSite("--pipe"), "tail", "-n", lines)
	if follow {
		command = append(command, "-F")
	}
	return append(command, s.LogFiles()...)
}

// RestartCommand reloads the PHP-FPM master of the site: running requests end,
// the workers start again with new code and settings.
func (s Site) RestartCommand() []string {
	return []string{"systemctl", "reload", fmt.Sprintf("flywp-site-%d-php.service", s.ID)}
}

// LogFiles are the nginx and PHP logs of the site. Root owns the folder of the nginx logs, and the
// group of the site reads it.
func (s Site) LogFiles() []string {
	nginx := filepath.Join("/var/log/nginx/sites", s.User)
	return []string{
		filepath.Join(nginx, "access.log"),
		filepath.Join(nginx, "error.log"),
		filepath.Join(s.Dir, "logs", "php", "error.log"),
	}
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
