package service

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cosmic-chimps/caravana/internal/s3"
	"github.com/cosmic-chimps/caravana/internal/selfbackup"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The restore of Caravana's own backup, run by `caravana admin restore` on the host before Caravana starts
// (feature 063, plan D8). It never runs inside a serving Caravana: it needs to work on a fresh server where
// there is none. What it does after the backup was opened (see RestoreFromBackup) is ordered so that nothing
// is written to Nomad and nothing is moved into the data folder until the whole file has been authenticated.

// The refusals of a host restore a caller tells apart (errors.Is).
var (
	// ErrRestoreTargetInUse: a Caravana is running on the data folder.
	ErrRestoreTargetInUse = errors.New("a Caravana is running on this data folder: stop it first")
	// ErrRestoreTargetNotEmpty: the data folder already holds a store with apps or people.
	ErrRestoreTargetNotEmpty = errors.New("the data folder already holds a Caravana database with data in it")
	// ErrNoSelfBackups: the destination has no backup of Caravana's.
	ErrNoSelfBackups = errors.New("there is no backup of Caravana at that destination")
	// ErrRestoreStoreTooNew: the backup's database was made by a newer Caravana than this one.
	ErrRestoreStoreTooNew = errors.New("the backup was made by a newer Caravana than this one")
)

// restoreInterrupted is the error of a deployment that was running when the backup was taken.
const restoreInterrupted = "interrupted: Caravana was restored from a backup"

// VariableImporter writes variables to Nomad: *deploy.Deployer.
type VariableImporter interface {
	ImportVariables(ctx context.Context, vars []selfbackup.Variable) (int, error)
}

// SelfBackupListing is one backup object of Caravana's, from its header.
type SelfBackupListing struct {
	Object string
	Size   int64
	// Meta is what the header says; Unreadable says the object's start isn't a backup's header.
	Meta       selfbackup.Meta
	Unreadable bool
}

// ListSelfBackupObjects lists the backups of Caravana under prefix, newest first, reading each one's header
// with a ranged GET. Nothing in the bucket is changed. Objects whose key isn't a backup's are left out.
func ListSelfBackupObjects(ctx context.Context, client *s3.Client, prefix string) ([]SelfBackupListing, error) {
	objs, err := client.List(ctx, selfbackup.Base(prefix))
	if err != nil {
		return nil, fmt.Errorf("list the backups: %w", err)
	}
	type keyed struct {
		obj s3.Object
		ts  int64
	}
	var found []keyed
	for _, o := range objs {
		if ts, ok := selfbackup.ParseObjectKey(prefix, o.Key); ok {
			found = append(found, keyed{o, ts})
		}
	}
	slices.SortFunc(found, func(a, b keyed) int { return int(b.ts - a.ts) })
	out := make([]SelfBackupListing, 0, len(found))
	for _, f := range found {
		l := SelfBackupListing{Object: f.obj.Key, Size: f.obj.Size}
		head, err := client.GetRange(ctx, f.obj.Key, selfbackup.HeaderMax)
		if err != nil {
			return nil, fmt.Errorf("read the header of %s: %w", f.obj.Key, err)
		}
		if h, err := selfbackup.ReadHeader(strings.NewReader(string(head))); err == nil {
			l.Meta = h.Meta
		} else {
			l.Unreadable = true
		}
		out = append(out, l)
	}
	return out, nil
}

// HostRestore is what `caravana admin restore` asks for.
type HostRestore struct {
	// DataDir is Caravana's data folder (where caravana.db goes).
	DataDir string
	// Client reaches the destination; Prefix is the destination's prefix.
	Client *s3.Client
	Prefix string
	// Key opens the backup. Object is the backup's key in the bucket, "" for the newest.
	Key    selfbackup.RecoveryKey
	Object string
	// Replace allows overwriting a data folder that holds apps or people; the old database is kept beside it.
	Replace bool
	// Variables writes the backup's variables to Nomad.
	Variables VariableImporter
	// Now is the clock (nil: the system's).
	Now func() time.Time
}

// HostRestoreResult says what a restore did.
type HostRestoreResult struct {
	ID       string
	Object   string
	Meta     selfbackup.Meta
	Manifest selfbackup.Manifest
	// Apps and People are how many the restored database holds, Variables how many were written to Nomad and
	// FailedDeployments how many deployments the restore failed as interrupted.
	Apps, People, Variables, FailedDeployments int
	// MovedAside is the path the old database was kept at, "" when there was none to keep.
	MovedAside string
}

// RestoreFromBackup restores Caravana's database and variables from a backup, before Caravana starts:
//
//  1. Refuse a data folder that is in use, or holds apps or people without Replace.
//  2. Pick the backup (the newest, or r.Object), download it into a temporary folder inside the data
//     folder and name both fingerprints if the key isn't the one it was made for.
//  3. Read the whole file: the database goes to the temporary folder, the variables stay in memory. Only
//     when the last chunk has been authenticated does anything go on, so a damaged, cut or changed file
//     writes nothing.
//  4. Check the database, open it (an older one is migrated forward), fail the deployments it holds that were
//     pending or running, drop the backup run it was copied during, and record the restore as pending.
//  5. Write the variables to Nomad, then move the database into place, owned like the data folder.
//
// The secrets (the keys, the variables' items) are never in an error or in the result.
func RestoreFromBackup(ctx context.Context, r HostRestore) (HostRestoreResult, error) {
	var res HostRestoreResult
	now := r.Now
	if now == nil {
		now = time.Now
	}
	state, err := store.InspectDir(ctx, r.DataDir)
	if err != nil {
		return res, err
	}
	switch {
	case state.InUse:
		return res, ErrRestoreTargetInUse
	case state.Apps+state.People > 0 && !r.Replace:
		return res, fmt.Errorf("%w (%d apps, %d people): to overwrite it, run again with --replace", ErrRestoreTargetNotEmpty, state.Apps, state.People)
	}

	object := r.Object
	if object == "" {
		list, err := ListSelfBackupObjects(ctx, r.Client, r.Prefix)
		if err != nil {
			return res, err
		}
		if len(list) == 0 {
			return res, ErrNoSelfBackups
		}
		object = list[0].Object
	} else if _, ok := selfbackup.ParseObjectKey(r.Prefix, object); !ok {
		return res, fmt.Errorf("%q is not a backup of Caravana under the prefix %q (caravana admin restore --list shows them)", object, r.Prefix)
	}
	res.Object = object

	if err := os.MkdirAll(r.DataDir, 0o700); err != nil {
		return res, fmt.Errorf("make the data folder: %w", err)
	}
	tmp, err := os.MkdirTemp(r.DataDir, "restore-")
	if err != nil {
		return res, fmt.Errorf("make a temporary folder in the data folder: %w", err)
	}
	defer os.RemoveAll(tmp)

	file := filepath.Join(tmp, "backup"+selfbackup.Extension)
	if err := downloadBackup(ctx, r.Client, object, file); err != nil {
		return res, err
	}
	db, vars, err := unpackBackup(file, tmp, r.Key, &res)
	if err != nil {
		return res, err
	}
	if err := selfbackup.CheckVariables(vars); err != nil {
		return res, fmt.Errorf("the variables in the backup: %w", err)
	}
	if err := os.Remove(file); err != nil {
		return res, fmt.Errorf("remove the downloaded backup: %w", err)
	}

	if err := store.QuickCheckFile(ctx, db); err != nil {
		return res, fmt.Errorf("the database in the backup: %w", err)
	}
	id, err := restoreID()
	if err != nil {
		return res, err
	}
	res.ID = id
	prepared, err := prepareDatabase(ctx, tmp, store.SelfRestore{ID: id, Object: object,
		BackupCreatedAt: res.Meta.CreatedAt, BackupVersion: res.Meta.Version, RestoredAt: now().UTC()})
	if err != nil {
		return res, err
	}
	res.Apps, res.People, res.FailedDeployments = prepared.Apps, prepared.People, prepared.FailedDeployments

	n, err := r.Variables.ImportVariables(ctx, vars)
	res.Variables = n
	if err != nil {
		return res, fmt.Errorf("write the variables to Nomad (%d of %d written; run the restore again, it replaces them): %w", n, len(vars), err)
	}

	if state.Apps+state.People > 0 {
		if res.MovedAside, err = keepOldDatabase(r.DataDir, now()); err != nil {
			return res, err
		}
	}
	if err := installRestoredDatabase(r.DataDir, db); err != nil {
		return res, err
	}
	return res, nil
}

// downloadBackup copies the object into path.
func downloadBackup(ctx context.Context, client *s3.Client, object, path string) error {
	body, err := client.Get(ctx, object)
	if err != nil {
		return fmt.Errorf("download the backup: %w", err)
	}
	defer body.Close()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("download the backup: %w", err)
	}
	if _, err := io.Copy(f, body); err != nil {
		f.Close()
		return fmt.Errorf("download the backup: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("download the backup: %w", err)
	}
	return nil
}

// unpackBackup reads the whole backup file. The database is written to folder, the variables are returned. The
// manifest and the header go in res. A file that doesn't open to its end is an error and the database it
// began to write is not to be used (the caller's folder is removed).
func unpackBackup(file, folder string, key selfbackup.RecoveryKey, res *HostRestoreResult) (dbPath string, vars []selfbackup.Variable, err error) {
	f, err := os.Open(file)
	if err != nil {
		return "", nil, fmt.Errorf("open the downloaded backup: %w", err)
	}
	defer f.Close()
	dbPath = filepath.Join(folder, selfbackup.DatabaseFile)
	var sawDB, sawVars bool
	h, err := selfbackup.Read(f, key, func(name string, size int64, body io.Reader) error {
		switch name {
		case selfbackup.DatabaseFile:
			if sawDB {
				return fmt.Errorf("%w: it holds two databases", selfbackup.ErrCorrupt)
			}
			sawDB = true
			out, err := os.OpenFile(dbPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
			if err != nil {
				return fmt.Errorf("write the database: %w", err)
			}
			if _, err := io.Copy(out, body); err != nil {
				out.Close()
				return err
			}
			return out.Close()
		case selfbackup.VariablesFile:
			if sawVars {
				return fmt.Errorf("%w: it holds two lists of variables", selfbackup.ErrCorrupt)
			}
			sawVars = true
			if err := json.NewDecoder(io.LimitReader(body, 256<<20)).Decode(&vars); err != nil {
				return fmt.Errorf("%w: the variables don't read", selfbackup.ErrCorrupt)
			}
			return nil
		case selfbackup.ManifestFile:
			if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&res.Manifest); err != nil {
				return fmt.Errorf("%w: the manifest doesn't read", selfbackup.ErrCorrupt)
			}
			return nil
		}
		_, err := io.Copy(io.Discard, body)
		return err
	})
	res.Meta = h.Meta
	if err != nil {
		var mismatch *selfbackup.KeyMismatchError
		if errors.As(err, &mismatch) {
			return "", nil, err
		}
		return "", nil, fmt.Errorf("open the backup: %w", err)
	}
	if !sawDB || !sawVars {
		return "", nil, fmt.Errorf("open the backup: %w: it has no database or no variables", selfbackup.ErrCorrupt)
	}
	return dbPath, vars, nil
}

// prepareDatabase opens the restored database in folder (migrating an older one forward), makes it ready
// (store.PrepareRestore) and closes it again so no write-ahead log is left beside it.
func prepareDatabase(ctx context.Context, folder string, r store.SelfRestore) (store.RestorePrepared, error) {
	st, err := store.Open(ctx, folder)
	if errors.Is(err, store.ErrStoreTooNew) {
		return store.RestorePrepared{}, fmt.Errorf("%w: install that version or a newer one, then restore again", ErrRestoreStoreTooNew)
	}
	if err != nil {
		return store.RestorePrepared{}, fmt.Errorf("open the database in the backup: %w", err)
	}
	prepared, err := st.PrepareRestore(ctx, r, restoreInterrupted)
	if cerr := st.Close(); err == nil && cerr != nil {
		err = fmt.Errorf("close the restored database: %w", cerr)
	}
	if err != nil {
		return store.RestorePrepared{}, err
	}
	for _, side := range []string{"-wal", "-shm"} {
		if info, err := os.Stat(filepath.Join(folder, selfbackup.DatabaseFile+side)); err == nil && info.Size() > 0 {
			return store.RestorePrepared{}, errors.New("the restored database left a write-ahead log behind; nothing was moved")
		}
	}
	return prepared, nil
}

// keepOldDatabase keeps the database that is in dataDir (and its write-ahead files) under a name of its own.
func keepOldDatabase(dataDir string, at time.Time) (string, error) {
	suffix := ".replaced-" + strconv.FormatInt(at.Unix(), 10)
	var kept string
	for _, side := range []string{"", "-wal", "-shm"} {
		from := filepath.Join(dataDir, selfbackup.DatabaseFile+side)
		if _, err := os.Lstat(from); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := os.Rename(from, from+suffix); err != nil {
			return "", fmt.Errorf("keep the old database: %w", err)
		}
		if side == "" {
			kept = from + suffix
		}
	}
	return kept, nil
}

// installRestoredDatabase moves the restored database into dataDir, without write-ahead files of an earlier one and owned
// like the folder (the command runs as root, Caravana as its own user).
func installRestoredDatabase(dataDir, db string) error {
	target := filepath.Join(dataDir, selfbackup.DatabaseFile)
	for _, side := range []string{"-wal", "-shm"} {
		if err := os.Remove(target + side); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove the old write-ahead file: %w", err)
		}
	}
	info, err := os.Stat(dataDir)
	if err != nil {
		return fmt.Errorf("read the data folder: %w", err)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		if err := os.Chown(db, int(st.Uid), int(st.Gid)); err != nil && !errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("give the database to the data folder's owner: %w", err)
		}
	}
	if err := os.Rename(db, target); err != nil {
		return fmt.Errorf("move the database into place: %w", err)
	}
	return nil
}

func restoreID() (string, error) {
	var b [16]byte
	if _, err := crand.Read(b[:]); err != nil {
		return "", fmt.Errorf("make an ID: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
