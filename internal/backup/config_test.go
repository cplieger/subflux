package backup

import (
	"testing"

	"go.yaml.in/yaml/v4"
)

func section(t *testing.T, src string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Content[0]
}

const storeDir = "/config/sqlite-live"

func TestParseConfig(t *testing.T) {
	if c, errs := ParseConfig(nil, storeDir); len(errs) > 0 || c != (Config{Enabled: true, Hour: 2, Keep: 7}) {
		t.Errorf("an absent section = %+v, %v; want seven backups, one every night at 2", c, errs)
	}
	want := Config{Hour: 0, Keep: 365, Path: "/config/backups"}
	if c, errs := ParseConfig(section(t, "{enabled: false, hour: 0, keep: 365, path: /config/backups}"), storeDir); len(errs) > 0 || c != want {
		t.Errorf("%+v, %v; want %+v", c, errs, want)
	}
	for src, path := range map[string]string{
		"path: backups":                     "backup.path",
		"path: /srv/backups/":               "backup.path",
		"path: /srv/../config":              "backup.path",
		"path: /config/sqlite-live":         "backup.path",
		"path: /config/sqlite-live/backups": "backup.path",
		"hour: 24":                          "backup.hour",
		"hour: -1":                          "backup.hour",
		"keep: 0":                           "backup.keep",
		"keep: 366":                         "backup.keep",
	} {
		if c, errs := ParseConfig(section(t, src), storeDir); len(errs) != 1 || errs[0].Path != path || c != (Config{}) {
			t.Errorf("%s = %+v, %v; want the zero Config and one error at %s", src, c, errs, path)
		}
	}
}
