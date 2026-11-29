package notefiles

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const copyOwner = "507f1f77bcf86cd799439011"
const copyFile = "507f1f77bcf86cd799439012"

func copyFixture(t *testing.T) (string, string, []byte) {
	t.Helper()
	root := t.TempDir()
	source := "files/original.dat"
	if err := os.Mkdir(filepath.Join(root, "files"), 0755); err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte("independent bytes\n"), 10000)
	if err := os.WriteFile(filepath.Join(root, source), body, 0600); err != nil {
		t.Fatal(err)
	}
	return root, source, body
}

func TestAttachmentCopyIndependentAndRetrySafe(t *testing.T) {
	root, source, body := copyFixture(t)
	var group sync.WaitGroup
	for i := 0; i < 4; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			copy, err := CopyAttachment(context.Background(), root, copyOwner, copyFile, source, int64(len(body)))
			if err != nil || copy.Size != int64(len(body)) || len(copy.Digest) != 64 {
				t.Error("concurrent retry failed", err)
			}
		}()
	}
	group.Wait()
	stored, _ := CopyPath(copyOwner, copyFile)
	name := filepath.Join(root, stored)
	before, err := os.Stat(filepath.Join(root, source))
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(name)
	if err != nil || os.SameFile(before, after) {
		t.Fatal("copy shared original inode", err)
	}
	if err = os.Remove(filepath.Join(root, source)); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(actual, body) {
		t.Fatal("deleting original damaged copy", err)
	}
	entries, err := os.ReadDir(filepath.Dir(name))
	if err != nil || len(entries) != 1 {
		t.Fatal("successful copy retained temporary files", err)
	}
}

func TestAttachmentCopyRejectsUnsafeOrIncompleteSources(t *testing.T) {
	for _, kind := range []string{"missing", "size", "traversal", "absolute", "backslash", "source-link", "parent-link", "destination-link", "changed-destination", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			root, source, body := copyFixture(t)
			expected := int64(len(body))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			outside := t.TempDir()
			switch kind {
			case "missing":
				source = "files/not-found"
			case "size":
				expected++
			case "traversal":
				source = "files/../original.dat"
			case "absolute":
				source = "/etc/passwd"
			case "backslash":
				source = `files\original.dat`
			case "source-link":
				source = "files/link"
				if err := os.Symlink(filepath.Join(root, "files/original.dat"), filepath.Join(root, source)); err != nil {
					t.Skip("symlinks unavailable", err)
				}
			case "parent-link":
				source = "files/link/original.dat"
				if err := os.Symlink(outside, filepath.Join(root, "files/link")); err != nil {
					t.Skip("symlinks unavailable", err)
				}
			case "destination-link":
				if err := os.Symlink(outside, filepath.Join(root, "files", copyOwner)); err != nil {
					t.Skip("symlinks unavailable", err)
				}
			case "changed-destination":
				stored, _ := CopyPath(copyOwner, copyFile)
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, stored)), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, stored), []byte("different"), 0600); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			if _, err := CopyAttachment(ctx, root, copyOwner, copyFile, source, expected); err == nil || strings.Contains(err.Error(), root) {
				t.Fatal("unsafe source accepted or path leaked", err)
			} else if kind == "missing" && !errors.Is(err, ErrCopyMissing) {
				t.Fatal("missing source not distinguished", err)
			}
		})
	}
}

func TestPreparedCopyCleanupOnlyOwnFiles(t *testing.T) {
	root, source, body := copyFixture(t)
	copied, err := CopyAttachment(context.Background(), root, copyOwner, copyFile, source, int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(filepath.Join(root, copied.Path))
	temp := filepath.Join(dir, ".ai-copy-"+copyFile+"-interrupted")
	if err = os.WriteFile(temp, []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "unrelated")
	if err = os.WriteFile(other, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err = RemovePreparedCopy(root, copyOwner, copyFile); err != nil {
			t.Fatal("cleanup not retry safe", err)
		}
	}
	for _, name := range []string{filepath.Join(root, copied.Path), temp} {
		if _, err = os.Stat(name); !os.IsNotExist(err) {
			t.Fatal("unused prepared file remained", name)
		}
	}
	if _, err = os.Stat(other); err != nil {
		t.Fatal("removed unrelated data", err)
	}
	if _, err = os.Stat(filepath.Join(root, source)); err != nil {
		t.Fatal("removed source file", err)
	}
}

func TestRewriteAttachmentLinks(t *testing.T) {
	old, replacement := copyOwner, copyFile
	ids := map[string]string{old: replacement}
	for _, endpoint := range []string{"/api2/attachments/download?attachId=", "/api2/file/getAttach?fileId=", "/api/file/getAttach?fileId=", "/attach/download?attachId="} {
		for _, body := range []string{"[Report](" + endpoint + old + ")", `<a href="` + endpoint + old + `&amp;download=1">Report</a>`} {
			rewritten := RewriteAttachmentLinks(body, ids)
			if strings.Contains(rewritten, old) || !strings.Contains(rewritten, replacement) {
				t.Fatal("attachment link not mapped", rewritten)
			}
		}
	}
	for _, body := range []string{old, "https://foreign.example/api2/file/getAttach?attachId=" + old, "/api2/file/other?attachId=" + old, "/api2/file/getAttach?attachId=" + old + "bad"} {
		if RewriteAttachmentLinks(body, ids) != body {
			t.Fatal("rewrote unrelated text or foreign URL", body)
		}
	}
}

func TestRewriteAttachmentLinksTrustedOrigins(t *testing.T) {
	old, replacement := copyOwner, copyFile
	ids := map[string]string{old: replacement}
	for _, origin := range []string{"https://notes.example", "https://NOTES.example:443", "//notes.example", "https://old.example:2443", "http://[::1]:9000"} {
		for _, path := range []string{"/api2/attachments/download?attachId=", "/api2/file/getAttach?fileId=", "/api/file/getAttach?fileId=", "/attach/download?attachId="} {
			body := `<a href="` + origin + path + strings.ToUpper(old) + `&amp;download=1#report">Report</a>`
			got := RewriteAttachmentLinks(body, ids, "https://notes.example", "https://old.example:2443", "http://[::1]:9000")
			if strings.Contains(got, origin) || strings.Contains(got, strings.ToUpper(old)) || !strings.Contains(got, replacement) || !strings.Contains(got, "#report") || !strings.Contains(got, "&amp;") {
				t.Fatalf("absolute attachment not independently mapped: %s", got)
			}
		}
	}
	for _, link := range []string{
		"https://foreign.example/api2/file/getAttach?fileId=" + old,
		"https://notes.example.evil.test/api2/file/getAttach?fileId=" + old,
		"https://notes.example:444/api2/file/getAttach?fileId=" + old,
		"http://notes.example/api2/file/getAttach?fileId=" + old,
		"//foreign.example/api2/file/getAttach?fileId=" + old,
		"https://notes.example@foreign.example/api2/file/getAttach?fileId=" + old,
		"https://user@notes.example/api2/file/getAttach?fileId=" + old,
		"https://foreign.example/redirect?next=https://notes.example/api2/file/getAttach?fileId=" + old,
		"https://foreign.example/redirect?next=/api2/file/getAttach?fileId=" + old,
		"/other?next=/api2/file/getAttach?fileId=" + old,
		"/api2/file/getAttach?attachId=" + old,
		"/api2/file/getAttach?fileId=" + old + "%ZZ",
	} {
		body := "[Report](" + link + ")"
		if got := RewriteAttachmentLinks(body, ids, "https://notes.example"); got != body {
			t.Fatalf("rewrote unrelated URL: %s -> %s", body, got)
		}
	}
}
