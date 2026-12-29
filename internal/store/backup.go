package store

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	backupFormat  = "barney-backup"
	backupVersion = 1

	// Bounds for uploaded archives and expanded contents.
	MaxBackupUploadBytes = 256 << 20
	maxBackupUnpackBytes = 512 << 20
	maxBackupFileBytes   = 256 << 20
)

// ErrInvalidBackup marks archive validation failures that should be returned
// to the operator as a 400 rather than a server error.
var ErrInvalidBackup = errors.New("invalid backup")

var safeProjectID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type backupManifest struct {
	Format          string          `json:"format"`
	Version         int             `json:"version"`
	CreatedAt       string          `json:"created_at"`
	ActiveProjectID string          `json:"active_project_id,omitempty"`
	Projects        []backupProject `json:"projects"`
}

type backupProject struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Domain    string `json:"domain"`
	Workspace string `json:"workspace,omitempty"`
}

// RestoreResult reports what a successful import restored.
type RestoreResult struct {
	Projects        int    `json:"projects"`
	PreImportBackup string `json:"pre_import_backup"`
}

// ExportBackup writes a portable tar.gz archive with the registry, every
// project workspace, and the master key needed to decrypt the stored secrets.
func (s *Store) ExportBackup(ctx context.Context, w io.Writer) error {
	return s.writeBackupArchive(ctx, w)
}

func (s *Store) writeBackupArchive(ctx context.Context, w io.Writer) error {
	if len(s.key) != 32 {
		return errors.New("backup: master key unavailable")
	}
	stage, err := os.MkdirTemp("", "barney-export-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	registrySnap := filepath.Join(stage, "registry.db")
	if err := snapshotDB(ctx, s.Registry, registrySnap); err != nil {
		return fmt.Errorf("backup registry: %w", err)
	}
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return fmt.Errorf("backup projects: %w", err)
	}
	activeID := ""
	if active, err := s.ActiveProject(ctx); err == nil {
		activeID = active.ID
	}
	manifest := backupManifest{
		Format:          backupFormat,
		Version:         backupVersion,
		CreatedAt:       stamp(s.now()),
		ActiveProjectID: activeID,
	}
	workspacesDir := filepath.Join(stage, "workspaces")
	workspaceFiles := []string{}
	for _, p := range projects {
		entry := backupProject{ID: p.ID, Name: p.Name, Domain: p.Domain}
		if p.ID == "" || !safeProjectID.MatchString(p.ID) {
			return fmt.Errorf("backup: unsafe project id %q", p.ID)
		}
		if p.DBPath != "" && !samePath(p.DBPath, s.registryPath) {
			if _, err := os.Stat(p.DBPath); err != nil {
				return fmt.Errorf("backup project %s: %w", p.ID, err)
			}
			if err := os.MkdirAll(workspacesDir, 0o700); err != nil {
				return err
			}
			dest := filepath.Join(workspacesDir, p.ID+".db")
			db, err := openSQLite(p.DBPath)
			if err != nil {
				return fmt.Errorf("backup project %s: %w", p.ID, err)
			}
			err = snapshotDB(ctx, db, dest)
			_ = db.Close()
			if err != nil {
				return fmt.Errorf("backup project %s: %w", p.ID, err)
			}
			entry.Workspace = path.Join("workspaces", p.ID+".db")
			workspaceFiles = append(workspaceFiles, entry.Workspace)
		}
		manifest.Projects = append(manifest.Projects, entry)
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "manifest.json"), manifestBytes, 0o600); err != nil {
		return err
	}
	keyData := base64.StdEncoding.EncodeToString(s.key) + "\n"
	if err := os.WriteFile(filepath.Join(stage, "master.key"), []byte(keyData), 0o600); err != nil {
		return err
	}
	sort.Strings(workspaceFiles)
	entries := append([]string{"manifest.json", "registry.db"}, workspaceFiles...)
	entries = append(entries, "master.key")

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	for _, rel := range entries {
		full := filepath.Join(stage, filepath.FromSlash(rel))
		info, err := os.Stat(full)
		if err != nil {
			return err
		}
		hdr := &tar.Header{
			Name:     rel,
			Mode:     0o600,
			Size:     info.Size(),
			ModTime:  s.now(),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(full)
		if err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// RestoreBackup validates an exported archive, re-encrypts its secrets with
// this install's master key, atomically replaces all local databases, and
// reopens the store. A safety archive of the previous state is written first.
func (s *Store) RestoreBackup(ctx context.Context, r io.Reader) (RestoreResult, error) {
	var result RestoreResult
	dataDir := filepath.Dir(s.registryPath)
	stage, err := os.MkdirTemp(dataDir, ".restore-*")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(stage)

	gz, err := gzip.NewReader(r)
	if err != nil {
		return result, fmt.Errorf("%w: not a gzip archive: %v", ErrInvalidBackup, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	seen := map[string]bool{}
	var total int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return result, fmt.Errorf("%w: read tar: %v", ErrInvalidBackup, err)
		}
		if hdr.Typeflag != tar.TypeReg {
			return result, fmt.Errorf("%w: unexpected entry type %q", ErrInvalidBackup, hdr.Name)
		}
		name := path.Clean(strings.ReplaceAll(hdr.Name, "\\", "/"))
		if !validArchiveEntry(name) {
			return result, fmt.Errorf("%w: unexpected file %q", ErrInvalidBackup, hdr.Name)
		}
		if seen[name] {
			return result, fmt.Errorf("%w: duplicate file %q", ErrInvalidBackup, name)
		}
		seen[name] = true
		if hdr.Size < 0 || hdr.Size > maxBackupFileBytes || total+hdr.Size > maxBackupUnpackBytes {
			return result, fmt.Errorf("%w: archive too large", ErrInvalidBackup)
		}
		total += hdr.Size
		dest := filepath.Join(stage, filepath.FromSlash(name))
		if !strings.HasPrefix(filepath.Clean(dest), filepath.Clean(stage)+string(os.PathSeparator)) {
			return result, fmt.Errorf("%w: unsafe path %q", ErrInvalidBackup, name)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return result, err
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return result, err
		}
		_, copyErr := io.Copy(out, io.LimitReader(tr, hdr.Size))
		closeErr := out.Close()
		if copyErr != nil {
			return result, fmt.Errorf("%w: extract %s: %v", ErrInvalidBackup, name, copyErr)
		}
		if closeErr != nil {
			return result, closeErr
		}
	}
	if !seen["manifest.json"] || !seen["registry.db"] || !seen["master.key"] {
		return result, fmt.Errorf("%w: manifest, registry.db and master.key are required", ErrInvalidBackup)
	}

	manifestBytes, err := os.ReadFile(filepath.Join(stage, "manifest.json"))
	if err != nil {
		return result, fmt.Errorf("%w: manifest: %v", ErrInvalidBackup, err)
	}
	var manifest backupManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return result, fmt.Errorf("%w: manifest: %v", ErrInvalidBackup, err)
	}
	if manifest.Format != backupFormat || manifest.Version != backupVersion {
		return result, fmt.Errorf("%w: unsupported format or version", ErrInvalidBackup)
	}
	keyBytes, err := os.ReadFile(filepath.Join(stage, "master.key"))
	if err != nil {
		return result, fmt.Errorf("%w: master key: %v", ErrInvalidBackup, err)
	}
	archiveKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(keyBytes)))
	if err != nil || len(archiveKey) != 32 {
		return result, fmt.Errorf("%w: invalid master key", ErrInvalidBackup)
	}
	archiveBox, err := newBox(archiveKey)
	if err != nil {
		return result, fmt.Errorf("%w: %v", ErrInvalidBackup, err)
	}

	manifestByID := map[string]backupProject{}
	for _, p := range manifest.Projects {
		if p.ID == "" || !safeProjectID.MatchString(p.ID) {
			return result, fmt.Errorf("%w: unsafe project id %q", ErrInvalidBackup, p.ID)
		}
		if p.Workspace != "" {
			expected := path.Join("workspaces", p.ID+".db")
			if p.Workspace != expected || !seen[expected] {
				return result, fmt.Errorf("%w: missing workspace for project %s", ErrInvalidBackup, p.ID)
			}
		}
		manifestByID[p.ID] = p
	}
	registryFile := filepath.Join(stage, "registry.db")
	if err := sqliteIntegrity(ctx, registryFile); err != nil {
		return result, fmt.Errorf("%w: registry: %v", ErrInvalidBackup, err)
	}
	for _, p := range manifest.Projects {
		if p.Workspace == "" {
			continue
		}
		wsPath := filepath.Join(stage, filepath.FromSlash(p.Workspace))
		if err := sqliteIntegrity(ctx, wsPath); err != nil {
			return result, fmt.Errorf("%w: workspace %s: %v", ErrInvalidBackup, p.ID, err)
		}
	}

	reg, err := openSQLite(registryFile)
	if err != nil {
		return result, fmt.Errorf("%w: open registry: %v", ErrInvalidBackup, err)
	}
	rows, err := reg.QueryContext(ctx, `SELECT id, db_path FROM projects ORDER BY created_at`)
	if err != nil {
		_ = reg.Close()
		return result, fmt.Errorf("%w: projects: %v", ErrInvalidBackup, err)
	}
	type stagedProject struct {
		id   string
		path string
	}
	var staged []stagedProject
	for rows.Next() {
		var p stagedProject
		if err := rows.Scan(&p.id, &p.path); err != nil {
			rows.Close()
			_ = reg.Close()
			return result, fmt.Errorf("%w: projects: %v", ErrInvalidBackup, err)
		}
		if _, ok := manifestByID[p.id]; !ok {
			rows.Close()
			_ = reg.Close()
			return result, fmt.Errorf("%w: project %s missing from manifest", ErrInvalidBackup, p.id)
		}
		staged = append(staged, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		_ = reg.Close()
		return result, fmt.Errorf("%w: projects: %v", ErrInvalidBackup, err)
	}
	rows.Close()
	if len(staged) == 0 {
		_ = reg.Close()
		return result, fmt.Errorf("%w: archive contains no projects", ErrInvalidBackup)
	}

	// Re-encrypt secrets with the current install's master key so imports work
	// even when the destination uses a different BARNEY_MASTER_KEY.
	if !bytes.Equal(archiveKey, s.key) {
		secretRows, err := reg.QueryContext(ctx, `SELECT name, ciphertext FROM secrets`)
		if err != nil {
			_ = reg.Close()
			return result, fmt.Errorf("%w: secrets: %v", ErrInvalidBackup, err)
		}
		type secretRow struct {
			name string
			ct   []byte
		}
		var secrets []secretRow
		for secretRows.Next() {
			var row secretRow
			if err := secretRows.Scan(&row.name, &row.ct); err != nil {
				secretRows.Close()
				_ = reg.Close()
				return result, fmt.Errorf("%w: secrets: %v", ErrInvalidBackup, err)
			}
			secrets = append(secrets, row)
		}
		if err := secretRows.Err(); err != nil {
			secretRows.Close()
			_ = reg.Close()
			return result, fmt.Errorf("%w: secrets: %v", ErrInvalidBackup, err)
		}
		secretRows.Close()
		tx, err := reg.BeginTx(ctx, nil)
		if err != nil {
			_ = reg.Close()
			return result, err
		}
		for _, row := range secrets {
			plain, err := decryptWith(archiveBox, row.ct)
			if err != nil {
				_ = tx.Rollback()
				_ = reg.Close()
				return result, fmt.Errorf("%w: secret %q cannot be decrypted with backup key", ErrInvalidBackup, row.name)
			}
			enc, err := encryptWith(s.box, plain)
			if err != nil {
				_ = tx.Rollback()
				_ = reg.Close()
				return result, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE secrets SET ciphertext = ? WHERE name = ?`, enc, row.name); err != nil {
				_ = tx.Rollback()
				_ = reg.Close()
				return result, err
			}
		}
		if err := tx.Commit(); err != nil {
			_ = reg.Close()
			return result, err
		}
	}

	projectsDir := filepath.Join(dataDir, "projects")
	tx, err := reg.BeginTx(ctx, nil)
	if err != nil {
		_ = reg.Close()
		return result, err
	}
	for _, p := range staged {
		target := s.registryPath
		if manifestByID[p.id].Workspace != "" {
			target = filepath.Join(projectsDir, p.id+".db")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE projects SET db_path = ? WHERE id = ?`, target, p.id); err != nil {
			_ = tx.Rollback()
			_ = reg.Close()
			return result, err
		}
	}
	// Force a fresh login on the restored install.
	if _, err := tx.ExecContext(ctx, `DELETE FROM refresh_tokens`); err != nil {
		_ = tx.Rollback()
		_ = reg.Close()
		return result, err
	}
	if err := tx.Commit(); err != nil {
		_ = reg.Close()
		return result, err
	}
	if _, err := reg.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		_ = reg.Close()
		return result, err
	}
	_ = reg.Close()

	// Safety archive of the current state before touching live files.
	backupsDir := filepath.Join(dataDir, "backups")
	if err := os.MkdirAll(backupsDir, 0o700); err != nil {
		return result, err
	}
	safetyName := fmt.Sprintf("pre-import-%s.tar.gz", s.now().Format("20060102-150405.000"))
	safetyPath := filepath.Join(backupsDir, safetyName)
	safety, err := os.OpenFile(safetyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return result, err
	}
	if err := s.writeBackupArchive(ctx, safety); err != nil {
		_ = safety.Close()
		_ = os.Remove(safetyPath)
		return result, fmt.Errorf("backup current state: %w", err)
	}
	if err := safety.Close(); err != nil {
		_ = os.Remove(safetyPath)
		return result, err
	}

	oldDir := filepath.Join(stage, "old")
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		return result, err
	}
	s.closeHandles()
	move := func(src, dst string) error {
		if _, err := os.Stat(src); err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		return os.Rename(src, dst)
	}
	rollback := func() {
		s.closeHandles()
		_ = os.Remove(s.registryPath)
		_ = os.Remove(s.registryPath + "-wal")
		_ = os.Remove(s.registryPath + "-shm")
		_ = os.RemoveAll(projectsDir)
		for _, suffix := range []string{"", "-wal", "-shm"} {
			_ = os.Rename(filepath.Join(oldDir, "registry.db"+suffix), s.registryPath+suffix)
		}
		_ = os.Rename(filepath.Join(oldDir, "projects"), projectsDir)
		_ = s.reopenAfterRestore(ctx)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := move(s.registryPath+suffix, filepath.Join(oldDir, "registry.db"+suffix)); err != nil {
			rollback()
			return result, fmt.Errorf("restore move old registry: %w", err)
		}
	}
	if err := move(projectsDir, filepath.Join(oldDir, "projects")); err != nil {
		rollback()
		return result, fmt.Errorf("restore move old projects: %w", err)
	}
	if err := os.Rename(registryFile, s.registryPath); err != nil {
		rollback()
		return result, fmt.Errorf("restore install registry: %w", err)
	}
	_ = os.Chmod(s.registryPath, 0o600)
	for _, p := range manifest.Projects {
		if p.Workspace == "" {
			continue
		}
		if err := os.MkdirAll(projectsDir, 0o700); err != nil {
			rollback()
			return result, err
		}
		src := filepath.Join(stage, filepath.FromSlash(p.Workspace))
		dst := filepath.Join(projectsDir, p.ID+".db")
		if err := os.Rename(src, dst); err != nil {
			rollback()
			return result, err
		}
		_ = os.Chmod(dst, 0o600)
	}
	if err := s.reopenAfterRestore(ctx); err != nil {
		rollback()
		return result, fmt.Errorf("restore reopen: %w", err)
	}
	result.Projects = len(staged)
	result.PreImportBackup = safetyPath
	return result, nil
}

func validArchiveEntry(name string) bool {
	if name == "manifest.json" || name == "registry.db" || name == "master.key" {
		return true
	}
	if !strings.HasPrefix(name, "workspaces/") || strings.Count(name, "/") != 1 {
		return false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(name, "workspaces/"), ".db")
	return id != "" && safeProjectID.MatchString(id) && strings.HasSuffix(name, ".db")
}

func snapshotDB(ctx context.Context, db *sql.DB, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	_ = os.Remove(dest)
	quoted := strings.ReplaceAll(filepath.Clean(dest), "'", "''")
	if _, err := db.ExecContext(ctx, "VACUUM INTO '"+quoted+"'"); err != nil {
		return err
	}
	_ = os.Chmod(dest, 0o600)
	return nil
}

func sqliteIntegrity(ctx context.Context, path string) error {
	db, err := openSQLite(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("integrity check: %s", result)
	}
	return nil
}

func samePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA == nil && errB == nil {
		return filepath.Clean(aa) == filepath.Clean(bb)
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func (s *Store) closeHandles() {
	if s.workspaceDB != nil {
		s.DB = s.Registry
		_ = s.workspaceDB.Close()
		s.workspaceDB = nil
	}
	if s.Registry != nil {
		_ = s.Registry.Close()
	}
	s.DB = nil
	s.Registry = nil
}

func (s *Store) reopenAfterRestore(ctx context.Context) error {
	registry, err := openSQLite(s.registryPath)
	if err != nil {
		return err
	}
	s.Registry = registry
	s.DB = registry
	s.workspaceDB = nil
	s.closed = false
	if err := s.migrateRegistry(ctx); err != nil {
		s.closeHandles()
		return err
	}
	project, err := s.ActiveProject(ctx)
	if err != nil {
		s.closeHandles()
		return err
	}
	if err := s.openWorkspace(ctx, project.DBPath); err != nil {
		s.closeHandles()
		return err
	}
	return nil
}

func newBox(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func encryptWith(box cipher.AEAD, plain []byte) ([]byte, error) {
	nonce := make([]byte, box.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return box.Seal(nonce, nonce, plain, nil), nil
}

func decryptWith(box cipher.AEAD, ciphertext []byte) ([]byte, error) {
	n := box.NonceSize()
	if len(ciphertext) < n {
		return nil, errors.New("store: secret too short")
	}
	return box.Open(nil, ciphertext[:n], ciphertext[n:], nil)
}
