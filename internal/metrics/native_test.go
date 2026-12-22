package metrics

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/flywp/server-cli/internal/dockerapi"
)

func TestNativeSites(t *testing.T) {
	srv := newServer(t)
	// Two CPUs.
	srv.write("proc/stat", "cpu  1000 0 0 800 0 0 0 0 0 0\ncpu0 1 2 3 4 5 6 7 8 0 0\ncpu1 1 2 3 4 5 6 7 8 0 0\n")
	srv.write("etc/passwd", "root:x:0:0:root:/root:/bin/bash\n"+
		"fly:x:1000:1000::/home/fly:/bin/bash\n"+
		"site_7:x:1001:1001::/home/fly/shop.example:/bin/bash\n"+
		"site_8:x:1002:1002::/srv/elsewhere:/bin/bash\n")
	slice := func(id string) string { return filepath.Join(nativeSitesSlice, "flywp-site-"+id+".slice") }
	srv.cgroupAt(slice("7"), 1000000, 300<<20, 100<<20)
	srv.cgroupAt(slice("8"), 1, 1, 0) // its home is not in the server user's home
	srv.cgroupAt(slice("9"), 1, 1, 0) // no user
	srv.write("etc/nginx/flywp/listen.conf", "listen 80;\n")
	c := sitesCollector(t, srv, nil)
	c.docker = dockerapi.New("/nonexistent/docker.sock") // no Docker on a native server
	base := time.Now().Add(time.Second)

	first, err := c.Sample(base)
	if err != nil {
		t.Fatal(err)
	}
	if got := siteNames(first.Sites); got != "[shop.example]" {
		t.Fatalf("sites = %s, want [shop.example]", got)
	}
	if m := first.Sites[0].MemoryUsedBytes; m == nil || *m != 200<<20 {
		t.Errorf("memory = %v, want %d", ptr(m), 200<<20)
	}
	if first.Sites[0].CPUPercent != nil {
		t.Errorf("cpu = %v in the first sample, want null", *first.Sites[0].CPUPercent)
	}

	// One minute: the slice uses 1.2 s of CPU of 120 s.
	srv.cgroupAt(slice("7"), 1000000+1200000, 300<<20, 100<<20)
	s, err := c.Sample(base.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if v := s.Sites[0].CPUPercent; v == nil || !near(*v, 1) {
		t.Errorf("cpu = %v, want 1", ptr(v))
	}
}

func TestNativeSharedServices(t *testing.T) {
	srv := newServer(t)
	srv.write("proc/stat", "cpu  1000 0 0 800 0 0 0 0 0 0\ncpu0 1 2 3 4 5 6 7 8 0 0\ncpu1 1 2 3 4 5 6 7 8 0 0\n")
	srv.write("etc/nginx/flywp/listen.conf", "listen 80;\n")
	srv.write("sys/fs/cgroup/cgroup.controllers", "cpu memory\n")
	service := func(name string) string { return filepath.Join("sys/fs/cgroup/system.slice", name+".service") }
	srv.cgroupAt(service("mysql"), 5000000, 500<<20, 100<<20)
	srv.cgroupAt(service("redis-server"), 1000000, 20<<20, 0)
	srv.cgroupAt(service("nginx"), 1000000, 40<<20, 10<<20)
	srv.cgroupAt(service("cron"), 1000000, 900<<20, 0) // not a shared service of the sites
	c := sitesCollector(t, srv, nil)
	c.docker = dockerapi.New("/nonexistent/docker.sock")
	base := time.Now().Add(time.Second)

	// No site runs: the shared services still show.
	first, err := c.Sample(base)
	if err != nil {
		t.Fatal(err)
	}
	if got := siteNames(first.Sites); got != "[.fly]" {
		t.Fatalf("sites = %s, want [.fly]", got)
	}
	if m := first.Sites[0].MemoryUsedBytes; m == nil || *m != 450<<20 {
		t.Errorf("memory = %v, want %d", ptr(m), 450<<20)
	}

	// One minute: MySQL uses 2.4 s and Redis 1.2 s of 120 s. nginx restarted, so its CPU time starts again.
	srv.cgroupAt(service("mysql"), 5000000+2400000, 500<<20, 100<<20)
	srv.cgroupAt(service("redis-server"), 1000000+1200000, 20<<20, 0)
	srv.cgroupAt(service("nginx"), 1000, 40<<20, 10<<20)
	s, err := c.Sample(base.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if v := s.Sites[0].CPUPercent; v == nil || !near(*v, 3) {
		t.Errorf("cpu = %v, want 3", ptr(v))
	}
}

func TestNativeRuntimeInStatus(t *testing.T) {
	srv := newServer(t)
	c := srv.collector(t.TempDir())
	c.docker = dockerapi.New("/nonexistent/docker.sock")
	if got := c.Status(t.Context()).Runtime; got != "docker" {
		t.Errorf("runtime = %q without /etc/nginx/flywp, want docker", got)
	}
	srv.write("etc/nginx/flywp/listen.conf", "listen 80;\n")
	if got := c.Status(t.Context()).Runtime; got != "native" {
		t.Errorf("runtime = %q, want native", got)
	}
}

func TestNativeSitesWithNoSiteRunning(t *testing.T) {
	srv := newServer(t)
	srv.write("etc/nginx/flywp/listen.conf", "listen 80;\n")
	srv.write("sys/fs/cgroup/cgroup.controllers", "cpu memory\n")
	c := sitesCollector(t, srv, nil)
	c.docker = dockerapi.New("/nonexistent/docker.sock")

	s, err := c.Sample(time.Now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if s.Sites == nil || len(s.Sites) != 0 {
		t.Errorf("sites = %v, want an empty list: a native server with no running site has no site, it is not unknown", s.Sites)
	}
}
