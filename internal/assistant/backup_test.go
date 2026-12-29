package assistant

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
)

func TestRestoreBackupToolRoundTrip(t *testing.T) {
	ctx := context.Background()
	a, st := testAssistant(t, nil)
	if err := st.SetSetting(ctx, "product", "before-backup"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertCompany(ctx, "acme.com", "Acme", "new"); err != nil {
		t.Fatal(err)
	}
	res, err := a.toolExportBackup(ctx, ToolContext{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var exported struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(res.Content), &exported); err != nil || exported.Path == "" {
		t.Fatalf("export path missing: %q err=%v", res.Content, err)
	}
	defer os.Remove(exported.Path)
	archive, err := os.ReadFile(exported.Path)
	if err != nil {
		t.Fatal(err)
	}

	if err := st.SetSetting(ctx, "product", "after-backup"); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]string{"archive_base64": base64.StdEncoding.EncodeToString(archive)})
	if _, err := a.toolRestoreBackup(ctx, ToolContext{}, payload); err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	var product string
	if err := st.GetSetting(ctx, "product", &product); err != nil || product != "before-backup" {
		t.Fatalf("product after restore = %q err=%v", product, err)
	}
	if _, err := st.CompanyByDomain(ctx, "acme.com"); err != nil {
		t.Fatalf("company lost after restore: %v", err)
	}
}
