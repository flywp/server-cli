package metrics

import (
	"bufio"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/flywp/server-cli/internal/agent/wire"
)

// nativeSitesSlice holds one systemd slice for each site of a native server
// (no Docker): flywp-site-<id>.slice, with the PHP-FPM master and the WP-Cron
// runs of the site user site_<id> (contract v0.7.0).
const nativeSitesSlice = "sys/fs/cgroup/flywp.slice/flywp-site.slice"

// sharedDirectory is the item of the services that all sites share, as the
// project in ~/.fly on a Docker server.
const sharedDirectory = ".fly"

// nativeSharedServices are the systemd services in that item on a native server.
var nativeSharedServices = []string{"mysql.service", "redis-server.service", "nginx.service"}

// isNative tells a native server: the FlyWP nginx folder exists and Docker is
// not installed. The CLI uses the same rule (internal/native.Detect).
func (c *Collector) isNative() bool {
	if _, err := os.Stat(c.file("etc/nginx/flywp")); err != nil {
		return false
	}
	_, err := os.Stat(c.file("usr/bin/dockerd"))
	return err != nil
}

// nativeSites measures each site slice of a native server at the tick cur,
// read at readAt. A site is the folder in the home folder of the server user
// that is the home of its site user, so its directory is the same as on
// Docker. A slice whose user has no such home is left out. The last item is the
// sum of the shared services (MySQL, Redis and nginx).
func (c *Collector) nativeSites(cur reading, readAt time.Time) []wire.Site {
	// systemd removes the parent slice when no site runs (all asleep, or none yet): no site, not "not known".
	entries, err := os.ReadDir(c.file(nativeSitesSlice))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.log.Debug("listing the site slices", "error", err)
		return nil
	}
	homes := c.siteHomes()

	at := cur.At.Add(time.Since(readAt))
	now := containerReadings{bootID: cur.BootID, at: at, usage: map[string]containerUsage{}}
	prev := c.prevContainers
	usable := prev != nil && prev.bootID == cur.BootID && at.After(prev.at) && at.Sub(prev.at) <= maxAge
	cpus, cpuErr := parseFile(c, "proc/stat", parseCPUCount)
	disk := c.walker.take()

	out := []wire.Site{}
	folders := map[string]string{}
	// add adds the CPU and memory of one cgroup to site, and tells if it read any of the two.
	add := func(site *wire.Site, key, cg string) bool {
		usec, cpuReadErr := parseFile(c, filepath.Join(cg, "cpu.stat"), parseCPUStat)
		if cpuReadErr == nil {
			cgID := fileID(c.file(cg))
			now.usage[key] = containerUsage{project: site.Directory, usec: usec, cgroup: cgID}
			if old, ok := prev.lookup(key); usable && ok && old.cgroup == cgID && usec >= old.usec && cpuErr == nil {
				us := float64(at.Sub(prev.at).Microseconds()) * float64(cpus)
				v := float64(usec-old.usec) / us * 100
				if site.CPUPercent != nil {
					v += *site.CPUPercent
				}
				v = min(v, 100)
				site.CPUPercent = &v
			}
		}
		mem, memErr := c.containerMemory(cg)
		if memErr == nil {
			if site.MemoryUsedBytes != nil {
				mem += *site.MemoryUsedBytes
			}
			site.MemoryUsedBytes = &mem
		}
		return cpuReadErr == nil || memErr == nil
	}
	finish := func(site wire.Site) {
		if d, ok := disk[site.Directory]; ok {
			site.DiskUsedBytes = &d.used
			site.FilesBytes = d.own
		}
		out = append(out, site)
		folders[site.Directory] = filepath.Join(c.home, site.Directory)
	}

	for _, e := range entries {
		id, ok := strings.CutPrefix(e.Name(), "flywp-site-")
		id, ok2 := strings.CutSuffix(id, ".slice")
		if !ok || !ok2 || !e.IsDir() || id == "" {
			continue
		}
		name, ok := homes["site_"+id]
		if !ok {
			continue
		}
		site := wire.Site{Directory: name}
		add(&site, "native:"+id, filepath.Join(nativeSitesSlice, e.Name()))
		finish(site)
	}

	shared, found := wire.Site{Directory: sharedDirectory}, false
	for _, service := range nativeSharedServices {
		found = add(&shared, "native:"+service, filepath.Join("sys/fs/cgroup/system.slice", service)) || found
	}
	if found {
		finish(shared)
	}

	c.prevContainers = &now
	slices.SortFunc(out, func(a, b wire.Site) int { return strings.Compare(a.Directory, b.Directory) })
	c.walker.start(folders, c.log)

	return out
}

// siteHomes maps each site user (site_<id>) to the name of its home folder,
// when that folder is in the home folder of the server user.
func (c *Collector) siteHomes() map[string]string {
	homes := map[string]string{}
	data, err := os.ReadFile(c.file("etc/passwd"))
	if err != nil {
		c.log.Debug("reading the users", "error", err)
		return homes
	}
	s := bufio.NewScanner(bytes.NewReader(data))
	for s.Scan() {
		fields := strings.Split(s.Text(), ":")
		if len(fields) < 6 || !strings.HasPrefix(fields[0], "site_") || !filepath.IsAbs(fields[5]) {
			continue
		}
		home := filepath.Clean(c.file(strings.TrimPrefix(fields[5], "/")))
		if filepath.Dir(home) == c.home {
			homes[fields[0]] = filepath.Base(home)
		}
	}
	return homes
}
