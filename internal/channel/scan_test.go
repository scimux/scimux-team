package channel

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ScanChats (R2): read-only, sums logs and blobs, skips what is not a chat.

func TestScanChatsSumsLogsAndBlobsOfChatsOnly(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "channels")
	if got, err := ScanChats(root); err != nil || got != nil {
		t.Fatalf("a missing root has no chats: %v %v", got, err)
	}
	s, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	owner := strings.Repeat("a", 32)
	if _, _, err := s.Put(owner, "c1", "title"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Append(owner, "c1", Comments, owner, []NewEntry{{Key: "k", Body: []byte(`{"n":1}`)}}); err != nil {
		t.Fatal(err)
	}
	// Stray entries that are not chats: a file under an owner, a file in the root,
	// a directory without channel.json, and an owner that is a file.
	chatDir := filepath.Join(root, owner, "c1")
	leftover := filepath.Join(root, owner, "leftover")
	if err := os.MkdirAll(leftover, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(leftover, "comments.jsonl"), make([]byte, 50), filePerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, owner, "stray"), []byte("x"), filePerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "stray-owner"), []byte("x"), filePerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chatDir, "not-a-dir"), []byte("x"), filePerm); err != nil {
		t.Fatal(err)
	}

	logs := func(name string) int64 {
		info, err := os.Stat(filepath.Join(chatDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	got, err := ScanChats(root)
	if err != nil {
		t.Fatal(err)
	}
	want := ChatBytes{Owner: owner, Chat: "c1", Bytes: logs(mirrorName) + logs(commentsName)}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("chats %+v, want only %+v", got, want)
	}
	sum := sha256.Sum256([]byte("hello"))
	if _, err := s.PutBlob(owner, "c1", hex.EncodeToString(sum[:]), []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if got, _ := ScanChats(root); got[0].Bytes != want.Bytes+5 {
		t.Fatalf("a blob adds its bytes: %+v", got)
	}
}

func TestScanChatsRefusesWhatItCannotCount(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	owner := strings.Repeat("b", 32)
	if _, _, err := s.Put(owner, "c2", "title"); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "channels")
	chatDir := filepath.Join(root, owner, "c2")

	// The root is a file: it cannot be listed.
	fileRoot := filepath.Join(t.TempDir(), "channels")
	if err := os.WriteFile(fileRoot, []byte("x"), filePerm); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanChats(fileRoot); err == nil {
		t.Fatal("a root that is a file is an error")
	}

	// An owner directory that cannot be listed (a seam: a directory read fails).
	read := readDir
	t.Cleanup(func() { readDir = read })
	calls := 0
	readDir = func(name string) ([]os.DirEntry, error) {
		calls++
		if calls == 2 {
			return nil, errors.New("disk")
		}
		return read(name)
	}
	if _, err := ScanChats(root); err == nil {
		t.Fatal("an owner that cannot be listed is an error")
	}
	readDir = read

	// A missing log is damage.
	if err := os.Rename(filepath.Join(chatDir, commentsName), filepath.Join(chatDir, "moved")); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanChats(root); err == nil {
		t.Fatal("a missing comments log is an error")
	}
	if err := os.Rename(filepath.Join(chatDir, "moved"), filepath.Join(chatDir, commentsName)); err != nil {
		t.Fatal(err)
	}

	// A blobs path that is a file is an error.
	if err := os.WriteFile(filepath.Join(chatDir, blobsName), []byte("x"), filePerm); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanChats(root); err == nil {
		t.Fatal("a blobs path that is a file is an error")
	}
}
