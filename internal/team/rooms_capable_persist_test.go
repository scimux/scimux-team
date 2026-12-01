package team

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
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
