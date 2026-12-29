package store

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testArchivedStore(t *testing.T, dir string, keyByte byte) *Store {
	t.Helper()
	key := bytes.Repeat([]byte{keyByte}, 32)
	st, err := Open(context.Background(), filepath.Join(dir, "barney.db"), key,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestBackupArchiveRoundTrip(t *testing.T) {
	ctx := context.Background()
	stA := testArchivedStore(t, t.TempDir(), 1)
	first, err := stA.ActiveProject(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stA.SetSetting(ctx, "product", "Widgets for teams"); err != nil {
		t.Fatal(err)
	}
	if err := stA.PutSecret(ctx, "SERPER_API_KEY", "serper-secret"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := stA.UpsertCompany(ctx, "acme.com", "Acme", "new"); err != nil {
		t.Fatal(err)
	}
	second, err := stA.NewProject(ctx, "Second", "second.io")
	if err != nil {
		t.Fatal(err)
	}
	if err := stA.SetSetting(ctx, "product", "Second product"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := stA.UpsertCompany(ctx, "second.io", "Second Co", "new"); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := stA.ExportBackup(ctx, &archive); err != nil {
		t.Fatalf("export: %v", err)
	}
	if archive.Len() == 0 {
		t.Fatal("empty archive")
	}

	// Restore into a different install with a different master key and old data.
	stB := testArchivedStore(t, t.TempDir(), 2)
	if err := stB.PutSecret(ctx, "OLD_KEY", "old-secret"); err != nil {
		t.Fatal(err)
	}
	if err := stB.SetSetting(ctx, "product", "Old product"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := stB.UpsertCompany(ctx, "old.com", "Old Co", "new"); err != nil {
		t.Fatal(err)
	}
	result, err := stB.RestoreBackup(ctx, bytes.NewReader(archive.Bytes()))
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if result.Projects != 2 {
		t.Fatalf("restored projects = %d, want 2", result.Projects)
	}
	if _, err := os.Stat(result.PreImportBackup); err != nil {
		t.Fatalf("pre-import safety archive missing: %v", err)
	}
	if got := stB.GetSecret(ctx, "SERPER_API_KEY"); got != "serper-secret" {
		t.Fatalf("secret after restore = %q, want serper-secret", got)
	}
	if got := stB.GetSecret(ctx, "OLD_KEY"); got != "" {
		t.Fatalf("old secret survived restore: %q", got)
	}
	projects, err := stB.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 2 {
		t.Fatalf("projects = %d, want 2", len(projects))
	}
	active, err := stB.ActiveProject(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if active.ID != second.ID {
		t.Fatalf("active project = %s, want %s", active.ID, second.ID)
	}
	var product string
	if err := stB.GetSetting(ctx, "product", &product); err != nil || product != "Second product" {
		t.Fatalf("second product = %q (err=%v)", product, err)
	}
	if _, err := stB.CompanyByDomain(ctx, "second.io"); err != nil {
		t.Fatalf("second workspace company missing: %v", err)
	}
	if _, err := stB.SwitchProject(ctx, first.ID); err != nil {
		t.Fatalf("switch to first: %v", err)
	}
	if err := stB.GetSetting(ctx, "product", &product); err != nil || product != "Widgets for teams" {
		t.Fatalf("first product = %q (err=%v)", product, err)
	}
	if _, err := stB.CompanyByDomain(ctx, "acme.com"); err != nil {
		t.Fatalf("first workspace company missing: %v", err)
	}
	if _, err := stB.CompanyByDomain(ctx, "old.com"); err == nil {
		t.Fatalf("old company survived restore")
	}
	// The destination keeps its own master key: new secrets work without the backup key.
	if err := stB.PutSecret(ctx, "NEW_KEY", "new-secret"); err != nil {
		t.Fatal(err)
	}
	if got := stB.GetSecret(ctx, "NEW_KEY"); got != "new-secret" {
		t.Fatalf("new secret after restore = %q", got)
	}
}

func TestRestoreBackupRejectsTraversal(t *testing.T) {
	ctx := context.Background()
	st := testArchivedStore(t, t.TempDir(), 3)
	if err := st.PutSecret(ctx, "KEEP", "keep-me"); err != nil {
		t.Fatal(err)
	}
	var bad bytes.Buffer
	gz := gzip.NewWriter(&bad)
	tw := tar.NewWriter(gz)
	payload := []byte("evil")
	_ = tw.WriteHeader(&tar.Header{Name: "../evil.txt", Mode: 0o600, Size: int64(len(payload)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(payload)
	_ = tw.Close()
	_ = gz.Close()
	if _, err := st.RestoreBackup(ctx, bytes.NewReader(bad.Bytes())); !errors.Is(err, ErrInvalidBackup) {
		t.Fatalf("traversal archive error = %v, want ErrInvalidBackup", err)
	}
	if _, err := st.RestoreBackup(ctx, strings.NewReader("not a gzip archive")); !errors.Is(err, ErrInvalidBackup) {
		t.Fatalf("garbage archive error = %v, want ErrInvalidBackup", err)
	}
	if got := st.GetSecret(ctx, "KEEP"); got != "keep-me" {
		t.Fatalf("live store damaged by rejected import: %q", got)
	}
}
