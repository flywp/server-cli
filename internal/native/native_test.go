package native

import (
	"os"
	"path/filepath"
	"slices"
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

	want := []string{"runuser", "-u", "site_7", "--", "/usr/local/lib/flywp/sites/site_7/php", "/usr/local/bin/wp", "--path=/home/fly/shop.example/app/public", "plugin", "list"}
	if got := site.WPCommand([]string{"plugin", "list"}); !slices.Equal(got, want) {
		t.Errorf("WPCommand = %v", got)
	}
	if got := site.RestartCommand(); !slices.Equal(got, []string{"systemctl", "reload", "flywp-site-7-php.service"}) {
		t.Errorf("RestartCommand = %v", got)
	}
}

func TestDetect(t *testing.T) {
	fakeServer(t)
	t.Setenv("PATH", t.TempDir()) // no docker
	if !Detect() {
		t.Error("a server with /etc/nginx/flywp and no docker is native")
	}
	Root = t.TempDir()
	if Detect() {
		t.Error("a server without /etc/nginx/flywp is not native")
	}
}
