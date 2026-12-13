package settings

import (
	"os"
	"path/filepath"
	"testing"
)

// FuzzLoad_alwaysAdmitsTheBase: for any file bytes, Hosts() is active and
// admits an IP literal and localhost, whatever the file holds or fails to
// load; Load never panics.
func FuzzLoad_alwaysAdmitsTheBase(f *testing.F) {
	for _, seed := range []string{
		"", "# c\n", "server: {}\n", "server: {allowed_hosts: []}\n", "server: {allowed_hosts: ~}\n",
		"server: {allowed_hosts: [nas.lan], log_format: yaml}\n", "server: {allowed_hosts: [\" \"]}\n",
		"server: {allowed_hosts: nas.lan}\n", "server: {allowed_hosts: [~]}\n", "server: [x]\n",
		"server: {allowed_hosts: [nas.lan]}\n---\n", "a: &s {allowed_hosts: [x]}\nserver: *s\n",
		"<<: {server: {allowed_hosts: [x]}}\n", "a: &k server\n*k: {allowed_hosts: [x]}\n",
		"server: {allowed_hosts: []}\nserver: {allowed_hosts: [x]}\n", "server: !!map {allowed_hosts: !!seq []}\n",
		"server: {allowed_hosts: [nas.lan, '${SUBFLUX_UNSET}']}\n", "x: &a 1\nserver: {allowed_hosts: [nas.lan]}\n",
		"server: !!str\n", "server: {allowed_hosts: !!str ~}\n",
	} {
		f.Add([]byte(seed))
	}
	dir := f.TempDir()
	path := filepath.Join(dir, "config.yaml")
	f.Fuzz(func(t *testing.T, data []byte) {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		srv, _ := Load(path, Registries{}).Server()
		if !srv.Hosts().Active() || !admits(srv, "192.0.2.5:8374") || !admits(srv, "localhost") {
			t.Fatalf("Hosts() for %q is not the active base", data)
		}
	})
}
