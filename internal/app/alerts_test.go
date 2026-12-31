package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/cplieger/go/apptest/alertrules"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// TestAlertRules holds alerts/promql.yaml to the registry serve builds, a
// Scanner's series registered as serve registers them. Released
// makes dropping or renaming a shipped rule a decision written here.
func TestAlertRules(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	st.Configure(status.SubjectProvider, []string{"a", "b"})
	var reason health.Facts
	reason.SetText(status.FactReason, status.ReasonDNS)
	st.Report(status.CodeProvider, "a", true, reason)
	st.Report(status.CodeConfig, "", true, nil)

	alertrules.CheckPromQL(t, filepath.Join("..", "..", "alerts"), alertrules.PromQL{
		Build: func(t testing.TB, read alertrules.ConditionRead) *measure.Registry {
			m, err := newMetrics(read, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			db := statedbtest.Open(t)
			set, err := mediasource.NewSet(nil, nil, mediasource.Deps{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(set.Close)
			sc := scan.New(scan.Deps{Store: scan.Library{Store: db}, Status: st, Schedule: rigSchedule}, set)
			if err := m.Register(sc.Collectors()...); err != nil {
				t.Fatal(err)
			}
			return m.Registry()
		},
		Read:  conditionRead(st),
		Codes: status.Codes,
		NoRule: map[string]string{
			string(status.CodeRestartPending):          "a requested restart, which the operator makes when convenient",
			string(status.CodeBackup):                  "SubfluxBackupStale reads the backup series, which also catch a backup that never runs",
			string(status.CodeTLSLeafFileUnwritten):    "the serving certificate in use still serves, and the status header shows the condition",
			string(status.CodeTLSCandidateRootInvalid): "the live root keeps signing, stage-root and activate-root refuse the candidate in words, and the status header shows it",
			string(status.CodeUnconfirmed):             "only old backups stay longer meanwhile, and the status shows it",
			"login_service_not_asked":                  "a provider that cannot be asked, and people sign in once a week then; the status shows it",
			"tls_files_expiring":                       "never raised: subflux takes no certificate from outside",
			"tls_files_failing":                        "never raised: subflux takes no certificate from outside",
			"host_list_empty":                          "never raised: an empty host list is the supported first-run setup, reached by the IP address",
			"host_list_refused":                        "never raised: a save and a start check every name",
			"host_setting_refused":                     "never raised: a save and a start check every name",
			"trusted_proxies_refused":                  "never raised: a save and a start check every entry",
		},
		Released: map[string]string{
			"SubfluxTargetDown":                 "",
			"SubfluxTargetAbsent":               "",
			"SubfluxHTTP5xx":                    "",
			"SubfluxProviderUnusable":           "",
			"SubfluxMediaUnavailable":           "",
			"SubfluxSourceUnreachable":          "",
			"SubfluxScanStalled":                "",
			"SubfluxStoreWriteFailing":          "",
			"SubfluxBackupStale":                "",
			"SubfluxKeyFileMissing":             "",
			"SubfluxLoginServiceSilent":         "",
			"SubfluxConfigNotLive":              "SubfluxSettingRefused",
			"SubfluxConfigFailed":               "SubfluxSettingRefused",
			"SubfluxSettingRefused":             "",
			"SubfluxAdminSocketFailed":          "",
			"SubfluxJobRecordsUnsaved":          "",
			"SubfluxSubtitleWritesWaiting":      "",
			"SubfluxProviderDataStale":          "",
			"SubfluxSourceDegraded":             "",
			"SubfluxSeriesOrderUnread":          "",
			"SubfluxSourceOverlapping":          "removed: two sources may list the same videos",
			"SubfluxMediaServerUnusable":        "",
			"SubfluxTrustedProxyRefused":        "removed: a save refuses such an entry",
			"SubfluxTrustedProxiesUnverifiable": "",
			"SubfluxTLSRootExpiring":            "",
			"SubfluxTLSReissueFailing":          "",
			"SubfluxConditionActive": "removed: split into one rule per code, SubfluxConfigNotLive, SubfluxAdminSocketFailed, " +
				"SubfluxJobRecordsUnsaved, SubfluxSubtitleWritesWaiting, SubfluxProviderDataStale, SubfluxSourceDegraded " +
				"and SubfluxMediaServerUnusable",
			"SubfluxProviderCredentialsRejected": "SubfluxProviderUnusable",
			"SubfluxMediaUnwritable":             "",
		},
	})
}
