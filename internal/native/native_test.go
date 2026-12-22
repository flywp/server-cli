package native

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fakeServer(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	Root = root
	t.Cleanup(func() { Root = "/" })
	for _, dir := range []string{"home/fly/shop.example/app/public", "home/fly/blog.example", "etc/nginx/sites-enabled", "etc/nginx/flywp"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	vhost := "server {\n    listen 80;\n    server_name shop.example www.shop.example;\n}\n"
	if err := os.WriteFile(filepath.Join(root, "etc/nginx/sites-enabled/site_7.conf"), []byte(vhost), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc/passwd"), []byte("site_7:x:1001:1001::/home/fly/shop.example:/bin/bash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	siteOf = func(folder string) (Site, error) {
		return Site{Dir: folder, User: "site_7", ID: 7}, nil
	}
	t.Cleanup(func() { siteOf = ownerSite })
	return root
}

func TestFindSite(t *testing.T) {
	root := fakeServer(t)
	shop := filepath.Join(root, "home/fly/shop.example")

	for name, tt := range map[string]struct{ domain, dir, want string }{
		"by folder name":       {domain: "shop.example", want: shop},
		"by an alias":          {domain: "www.shop.example", want: shop},
		"from a folder inside": {dir: filepath.Join(shop, "app/public"), want: shop},
		"from the site folder": {dir: shop, want: shop},
	} {
		t.Run(name, func(t *testing.T) {
			site, err := FindSite(tt.domain, tt.dir)
			if err != nil || site.Dir != tt.want {
				t.Fatalf("FindSite = %v, %v; want %s", site.Dir, err, tt.want)
			}
		})
	}

	if _, err := FindSite("", filepath.Join(root, "home/fly")); err == nil {
		t.Error("the home folder itself is not a site")
	}
	if _, err := FindSite("nope.example", ""); err == nil {
		t.Error("an unknown domain is not a site")
	}
}

func TestCommands(t *testing.T) {
	site := Site{Dir: "/home/fly/shop.example", User: "site_7", ID: 7}
	prefix := []string{"systemd-run", "--quiet", "--pty", "--wait", "--collect", "--expand-environment=no", "--slice=flywp-site-7.slice", "--uid=site_7", "--gid=site_7", "--property=BindPaths=/var/lib/flywp/tmp/site_7:/tmp", "--working-directory=/home/fly/shop.example/app", "--setenv=HOME=/home/fly/shop.example", "--setenv=PATH=/usr/local/lib/flywp/sites/site_7:/usr/local/bin:/usr/bin:/bin"}

	if got := site.WPCommand([]string{"plugin", "list"}, true); !slices.Equal(got, append(slices.Clone(prefix), "wp", "--path=/home/fly/shop.example/app/public", "plugin", "list")) {
		t.Errorf("WPCommand in a terminal = %v", got)
	}
	if got := site.WPCommand(nil, false); got[2] != "--pipe" {
		t.Errorf("WPCommand without a terminal uses %s, want --pipe", got[2])
	}
	if got := site.RestartCommand(); !slices.Equal(got, []string{"systemctl", "reload", "flywp-site-7-php.service"}) {
		t.Errorf("RestartCommand = %v", got)
	}
	logs := []string{"tail", "-n", "5", "-F", "/var/log/nginx/sites/site_7/access.log", "/var/log/nginx/sites/site_7/error.log", "/home/fly/shop.example/logs/php/error.log"}
	if got := site.LogCommand("5", true); !slices.Contains(got, "--uid=site_7") || !slices.Equal(got[len(got)-len(logs):], logs) {
		t.Errorf("LogCommand = %v, want %v as the site user", got, logs)
	}
}

func TestPrintableWriter(t *testing.T) {
	var b strings.Builder
	_, _ = PrintableWriter(&b).Write([]byte("ok\x1b[2J\tline\n"))
	if b.String() != "ok?[2J\tline\n" {
		t.Errorf("PrintableWriter = %q", b.String())
	}
}

func TestDetect(t *testing.T) {
	fakeServer(t)
	if !Detect() {
		t.Error("a server with /etc/nginx/flywp and no docker is native")
	}
	if err := os.MkdirAll(filepath.Join(Root, "usr/bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Root, "usr/bin/dockerd"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if Detect() {
		t.Error("a server with dockerd is not native")
	}
}
