package channel

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// G1b item 2: Usage is exact for the comments log size and the blobs of one
// channel, survives a restart, and never counts a duplicate blob twice.

func TestUsageIsExactAndSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	opts := Options{MaxLogBytes: 1000, MaxBlobBytes: 2000, MaxBlobsPerChannel: 3}
	s, err := Open(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	owner, chat := strings.Repeat("a", 32), "c1"
	if _, _, err := s.Put(owner, chat, "title"); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "channels", owner, chat, "comments.jsonl")
	want := Usage{LogMax: 1000, BlobMax: 2000, BlobsMax: 3}
	if got, err := s.Usage(owner, chat); err != nil || got != want {
		t.Fatalf("a new channel: %+v %v, want %+v", got, err, want)
	}
	if _, _, err := s.Append(owner, chat, Comments, owner, []NewEntry{{Key: "k", Body: []byte(`{"n":1}`)}}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("hello")
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:])
	if _, err := s.PutBlob(owner, chat, id, data); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutBlob(owner, chat, id, data); err != nil {
		t.Fatal(err)
	}
	want = Usage{LogBytes: info.Size(), LogMax: 1000, BlobBytes: 5, BlobMax: 2000, Blobs: 1, BlobsMax: 3}
	if got, err := s.Usage(owner, chat); err != nil || got != want {
		t.Fatalf("after a post and a duplicate upload: %+v %v, want %+v", got, err, want)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.Usage(owner, chat); err != nil || got != want {
		t.Fatalf("after a restart: %+v %v, want %+v", got, err, want)
	}
}

func TestUsageFailsWhenTheFirstScanCannotRead(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := os.RemoveAll(filepath.Join(dir, "channels")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Usage(strings.Repeat("c", 32), "c2"); err == nil {
		t.Fatal("a channels directory that is gone fails the first scan")
	}
}

func TestUsageRefusesWhatItCannotReadExactly(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	owner := strings.Repeat("b", 32)
	if _, _, err := s.Put(owner, "c2", "title"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Usage("bad", "c2"); err != ErrInvalid {
		t.Fatalf("a malformed owner: %v", err)
	}
	if _, err := s.Usage(owner, "missing"); err != ErrNotFound {
		t.Fatalf("a missing channel: %v", err)
	}
	chatDir := filepath.Join(dir, "channels", owner, "c2")
	if err := os.Rename(filepath.Join(chatDir, "comments.jsonl"), filepath.Join(chatDir, "gone.jsonl")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Usage(owner, "c2"); err == nil {
		t.Fatal("a missing comments log is an error")
	}
	if err := os.Rename(filepath.Join(chatDir, "gone.jsonl"), filepath.Join(chatDir, "comments.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chatDir, blobsName), []byte("x"), filePerm); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Usage(owner, "c2"); err == nil {
		t.Fatal("a blobs path that is a file is an error")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Usage(owner, "c2"); err == nil {
		t.Fatal("a closed store is an error")
	}
}
