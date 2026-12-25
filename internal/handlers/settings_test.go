package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"

	"github.com/alvor-technologies/iag-platform-go/settings"

	"github.com/iag/dms/backend/internal/config"
)

// Every variable the service reads is either listed on IAG Admin's
// Distribution page or deliberately hidden. A new variable in the config, the
// event bus or the handlers fails this test until it is declared in settings.go.
func TestEverySettingIsDeclaredOrHidden(t *testing.T) {
	declared := map[string]bool{}
	for _, k := range SettingsRegistry(config.Config{}).Keys() {
		declared[k] = true
	}
	for _, k := range hiddenSettings {
		if declared[k] {
			t.Errorf("%s is both declared and hidden", k)
		}
		declared[k] = true
	}
	// Older names of CORS_ALLOWED_ORIGINS, declared there (platform corsenv).
	for _, k := range []string{"CORS_ALLOW_ORIGIN", "CORS_ORIGIN", "ALLOWED_ORIGINS", "CORS_ORIGINS"} {
		declared[k] = true
	}
	re := regexp.MustCompile(`(?:envOr|getenv|os\.Getenv|os\.LookupEnv|intEnv)\("([A-Z][A-Z0-9_]+)"`)
	for _, f := range []string{
		"../config/config.go", "../config/listen.go", "../events/bus.go", "../db/db.go",
		"writes.go", "../../main.go", "../../cmd/migrate/main.go",
	} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllSubmatch(src, -1) {
			if !declared[string(m[1])] {
				t.Errorf("%s reads %s, which is neither declared in settings.go nor in hiddenSettings", f, m[1])
			}
		}
	}
}

func TestSettingsReportHidesSecrets(t *testing.T) {
	t.Setenv("SERVICE_CLIENT_SECRET", "very-secret-value-123")
	t.Setenv("S3_SECRET_ACCESS_KEY", "very-secret-s3-key")
	t.Setenv("FINANCE_URL", "http://u:p@iag-finance.railway.internal:4000")
	c := config.Config{
		ServiceClientSecret: "very-secret-value-123", S3SecretAccessKey: "very-secret-s3-key",
		FinanceURL: os.Getenv("FINANCE_URL"), FinanceCreditHoldEnabled: true,
	}
	w := httptest.NewRecorder()
	SettingsRegistry(c).Handler()(w, httptest.NewRequest(http.MethodGet, "/v1/admin/settings", nil))
	var rep settings.Report
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`very-secret|u:p@`).MatchString(w.Body.String()) {
		t.Fatalf("report leaks a secret: %s", w.Body.String())
	}
	for _, v := range rep.Settings {
		if v.Key == "FINANCE_CREDIT_HOLD_ENABLED" && (v.Value != true || v.ConnectsTo != "finance" || !v.Critical) {
			t.Fatalf("FINANCE_CREDIT_HOLD_ENABLED: %+v", v)
		}
		if v.Key == "FINANCE_URL" && (v.Value != "http://iag-finance.railway.internal:4000" || v.Source != "deployment") {
			t.Fatalf("FINANCE_URL: %+v", v)
		}
	}
}
