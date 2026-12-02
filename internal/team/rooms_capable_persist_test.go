package team

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
	"github.com/scimux/scimux-team/internal/registry"
)

// D2: the capable seats are kept in <rooms>/capable.json, so a restart keeps
// them. A missing or damaged file means none. A seat is written once, when it is
// first seen. A failed write does not stop the answer. The sweep drops revoked seats.

func capableFile(rp *roomParty) string { return filepath.Join(rp.roomsDir, capableName) }

func alwaysActive(string) bool { return true }

func TestCapableSeatsSurviveARestart(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	rp.h.roomsDir = rp.roomsDir
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ben, "")
	rp.h.capable = nil // a restart starts with an empty memory
	rp.h.restoreCapable(alwaysActive)
	if got := capableOf(t, rp, ada); len(got) != 1 || got[0] != inst(0x22) {
		t.Fatalf("after a restart the seat that asked is still capable: %v", got)
	}
}

func TestMissingOrDamagedCapableFileMeansNoSeats(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	rp.h.roomsDir = rp.roomsDir
	ada := rp.seat(t, 0x11, "ada")
	if err := os.WriteFile(capableFile(rp), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	rp.h.restoreCapable(alwaysActive)
	if got := capableOf(t, rp, ada); len(got) != 0 {
		t.Fatalf("a damaged file means no seats: %v", got)
	}
	// The answer always carries the key, as an empty list when nobody is capable.
	if body := callOK(t, rp.h, roomsGET, "/v1/rooms", ada, ""); !strings.Contains(body, `"capable_seats":[]`) {
		t.Fatalf("the list is sent as [] when empty: %s", body)
	}
}

func TestASeatAlreadyKnownIsNotWrittenAgain(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	rp.h.roomsDir = rp.roomsDir
	rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ben, "")
	if _, err := os.Stat(capableFile(rp)); err != nil {
		t.Fatalf("the first ask writes the file: %v", err)
	}
	if err := os.Remove(capableFile(rp)); err != nil {
		t.Fatal(err)
	}
	callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ben, "")
	if _, err := os.Stat(capableFile(rp)); !os.IsNotExist(err) {
		t.Fatalf("a seat already known does not rewrite the file: %v", err)
	}
}

func TestAFailedWriteKeepsTheSeatServing(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	rp.h.roomsDir = rp.roomsDir
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	// The temporary name is a directory, so the write fails.
	if err := os.Mkdir(capableFile(rp)+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ben, "")
	if got := capableOf(t, rp, ada); len(got) != 1 || got[0] != inst(0x22) {
		t.Fatalf("the answer and memory keep the seat when the write fails: %v", got)
	}
}

func TestRevokedSeatsArePrunedOnTheSweep(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	rp.h.roomsDir = rp.roomsDir
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ben, "")
	if status, _, body := call(rp.h, roomsDEL, "/v1/seat", ben, ""); status != 204 {
		t.Fatalf("revoke %d %s", status, body)
	}
	rp.h.pruneCapable(func(id string) bool { _, ok := rp.reg.Seat(id); return ok })
	if _, kept := rp.h.capable[inst(0x22)]; kept {
		t.Fatal("the sweep drops a revoked seat from memory")
	}
	if got := loadCapable(rp.roomsDir); len(got) != 0 {
		t.Fatalf("the sweep drops a revoked seat from the file: %v", got)
	}
	if got := capableOf(t, rp, ada); len(got) != 0 {
		t.Fatalf("no capable seats after the sweep: %v", got)
	}
}

// loadCapable's branches: missing, oversized, unreadable (a directory in its
// place), damaged, and a valid file.
func TestLoadCapableRules(t *testing.T) {
	seed := func(t *testing.T, content string) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, capableName), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	if got := loadCapable(t.TempDir()); len(got) != 0 {
		t.Fatalf("a missing file means none: %v", got)
	}
	if got := loadCapable(seed(t, strings.Repeat("x", maxCapableBytes+1))); len(got) != 0 {
		t.Fatalf("an oversized file means none: %d", len(got))
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, capableName), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := loadCapable(dir); len(got) != 0 {
		t.Fatalf("a directory in place of the file means none: %v", got)
	}
	if got := loadCapable(seed(t, `["not-closed"`)); len(got) != 0 {
		t.Fatalf("a damaged file means none: %v", got)
	}
	if got := loadCapable(seed(t, `["`+inst(0x22)+`","`+inst(0x11)+`"]`)); len(got) != 2 || !got[inst(0x11)] || !got[inst(0x22)] {
		t.Fatalf("a valid file lists its seats: %v", got)
	}
}

// Without a rooms directory (no rooms store) a seat is kept in memory only, and
// the sweep drops it from memory alone.
func TestANoteWithoutARoomsDirKeepsMemoryOnly(t *testing.T) {
	h := newHandler(openRegistry(t, t.TempDir(), registry.Options{Name: "relay a", Now: fixedNow, Entropy: &seqReader{}}))
	h.noteCapable(inst(0x22))
	h.noteCapable(inst(0x22))
	if !h.capable[inst(0x22)] {
		t.Fatal("the seat is remembered in memory")
	}
	h.pruneCapable(func(string) bool { return false })
	if len(h.capable) != 0 {
		t.Fatal("a revoked seat is dropped from memory when there is no rooms directory")
	}
}

// A revoked seat is left out of the answer even before the sweep has pruned it.
func TestCapableListSkipsAUnregisteredSeatBeforeTheSweep(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ben, "")
	if _, err := rp.reg.RevokeSeat(inst(0x22)); err != nil {
		t.Fatal(err)
	}
	if got := capableOf(t, rp, ada); len(got) != 0 {
		t.Fatalf("a revoked seat is not reported before the sweep: %v", got)
	}
}
