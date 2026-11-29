package notefiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

const MaxCopyFileBytes = int64(32 * 1024 * 1024)

var (
	ErrCopyMissing = errors.New("aiAttachmentMissing")
	ErrCopyInvalid = errors.New("aiAttachmentInvalid")
	ErrCopyFailed  = errors.New("aiAttachmentCopyFailed")
	copyID         = regexp.MustCompile(`^[a-f0-9]{24}$`)
)

type CopiedFile struct {
	Path, Name, Digest string
	Size               int64
}

// CopyPath is derived only from server-generated IDs. It never accepts a
// destination path, original filename or model-controlled filesystem input.
func CopyPath(owner, id string) (string, error) {
	if !copyID.MatchString(owner) || !copyID.MatchString(id) {
		return "", ErrCopyInvalid
	}
	return "files/" + owner + "/ai-attachments/" + id + "/" + id + ".bin", nil
}

func managedCopyPath(root, stored string, mkdir bool) (string, error) {
	if strings.HasPrefix(stored, "/") && !strings.HasPrefix(stored, "//") {
		stored = stored[1:] // older managed paths can have one leading slash
	}
	if strings.ContainsAny(stored, "\\\x00:") || path.Clean(stored) != stored || (!strings.HasPrefix(stored, "files/") && !strings.HasPrefix(stored, "public/upload/")) {
		return "", ErrCopyInvalid
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", ErrCopyFailed
	}
	current := base
	parts := strings.Split(stored, "/")
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", ErrCopyInvalid
		}
		current = filepath.Join(current, part)
		stat, err := os.Lstat(current)
		if os.IsNotExist(err) {
			if i == len(parts)-1 || !mkdir {
				return current, os.ErrNotExist
			}
			if err = os.Mkdir(current, 0750); err != nil && !os.IsExist(err) {
				return "", ErrCopyFailed
			}
			stat, err = os.Lstat(current)
		}
		if err != nil {
			return "", ErrCopyFailed
		}
		if stat.Mode()&os.ModeSymlink != 0 || (i == len(parts)-1 && !stat.Mode().IsRegular()) || (i < len(parts)-1 && !stat.IsDir()) {
			return "", ErrCopyInvalid
		}
	}
	return current, nil
}

func openCopyFile(name string) (*os.File, os.FileInfo, error) {
	before, err := os.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return nil, nil, ErrCopyInvalid
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, nil, ErrCopyFailed
	}
	actual, err := f.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(before, actual) {
		f.Close()
		return nil, nil, ErrCopyInvalid
	}
	return f, actual, nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) error {
	buffer := make([]byte, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := src.Read(buffer)
		if n > 0 {
			written, writeErr := dst.Write(buffer[:n])
			if writeErr != nil || written != n {
				return ErrCopyFailed
			}
		}
		if err == io.EOF {
			return ctx.Err()
		}
		if err != nil {
			return ErrCopyFailed
		}
	}
}

// CopyAttachment publishes a complete independent file without overwriting an
// existing destination. SQL approval must hold the account operation lock and
// a durable file-copy receipt before calling this function. An interrupted
// copy leaves only receipt-owned files for later recovery; never delete a
// published destination in an HTTP rollback handler.
func CopyAttachment(ctx context.Context, root, owner, id, source string, expected int64) (CopiedFile, error) {
	result := CopiedFile{}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if expected < 0 || expected > MaxCopyFileBytes {
		return result, ErrCopyInvalid
	}
	stored, err := CopyPath(owner, id)
	if err != nil {
		return result, err
	}
	sourcePath, err := managedCopyPath(root, source, false)
	if os.IsNotExist(err) {
		return result, ErrCopyMissing
	}
	if err != nil {
		return result, err
	}
	in, before, err := openCopyFile(sourcePath)
	if err != nil {
		return result, err
	}
	defer in.Close()
	if before.Size() != expected {
		return result, ErrCopyInvalid
	}
	dest, err := managedCopyPath(root, stored, true)
	if err != nil && !os.IsNotExist(err) {
		return result, err
	}
	if err == nil {
		existing, statErr := os.Lstat(dest)
		if statErr != nil || os.SameFile(before, existing) {
			return result, ErrCopyInvalid
		}
	}
	out, err := os.CreateTemp(filepath.Dir(dest), ".ai-copy-"+id+"-")
	if err != nil {
		return result, ErrCopyFailed
	}
	defer func() { out.Close(); os.Remove(out.Name()) }()
	hash := sha256.New()
	if err = copyWithContext(ctx, io.MultiWriter(out, hash), io.LimitReader(in, expected+1)); err != nil {
		return result, err
	}
	after, err := in.Stat()
	if err != nil || after.Size() != expected || !before.ModTime().Equal(after.ModTime()) {
		return result, ErrCopyInvalid
	}
	stat, err := out.Stat()
	if err != nil || stat.Size() != expected {
		return result, ErrCopyInvalid
	}
	if out.Sync() != nil || out.Close() != nil {
		return result, ErrCopyFailed
	}
	checksum := hex.EncodeToString(hash.Sum(nil))
	if err = os.Link(out.Name(), dest); err != nil {
		if !os.IsExist(err) {
			return result, ErrCopyFailed
		}
		// A retry reuses only a complete file with identical bytes. It never
		// repairs an unexpected destination by replacing it in place.
		existing, stat, err := openCopyFile(dest)
		if err != nil {
			return result, err
		}
		h := sha256.New()
		err = copyWithContext(ctx, h, io.LimitReader(existing, expected+1))
		existing.Close()
		if err != nil {
			return result, err
		}
		if stat.Size() != expected || hex.EncodeToString(h.Sum(nil)) != checksum {
			return result, ErrCopyInvalid
		}
	}
	if runtime.GOOS != "windows" {
		dir, err := os.Open(filepath.Dir(dest))
		if err != nil {
			return result, ErrCopyFailed
		}
		err = dir.Sync()
		dir.Close()
		if err != nil {
			return result, ErrCopyFailed
		}
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	return CopiedFile{Path: stored, Name: path.Base(stored), Digest: checksum, Size: expected}, nil
}

// RemovePreparedCopy is called only for a stale durable receipt while holding
// the same account lock used by approval, after checking live/history refs.
func RemovePreparedCopy(root, owner, id string) error {
	stored, err := CopyPath(owner, id)
	if err != nil {
		return err
	}
	name, err := managedCopyPath(root, stored, false)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	// A missing parent means that this receipt never prepared any file.
	if os.IsNotExist(err) && path.Base(filepath.ToSlash(name)) != id+".bin" {
		return nil
	}
	if err = os.Remove(name); err != nil && !os.IsNotExist(err) {
		return ErrCopyFailed
	}
	entries, err := os.ReadDir(filepath.Dir(name))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return ErrCopyFailed
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".ai-copy-"+id+"-") {
			continue
		}
		temp, err := managedCopyPath(root, path.Join(path.Dir(stored), entry.Name()), false)
		if err != nil {
			return ErrCopyInvalid
		}
		if err = os.Remove(temp); err != nil && !os.IsNotExist(err) {
			return ErrCopyFailed
		}
	}
	return nil
}
