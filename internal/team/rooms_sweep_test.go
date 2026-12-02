package team

import (
	"errors"
	"net/http"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// Revoking a seat removes it from every room it was in (D-j): groups it leaves
// empty are deleted, its direct chats and self-chat are deleted, general and
// other seats' rooms are untouched.
func TestRevokedSeatLeavesItsRoomsAndTheyAreSwept(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	chen := rp.seat(t, 0x33, "chen")
	shared := roomCreate(t, rp, ada, "shared")
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+shared.Chat+"/membership", ben, "")
	solo := roomCreate(t, rp, ben, "solo")
	kept := roomCreate(t, rp, chen, "kept")
	callOK(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ada, "")
	callOK(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ben, "")
	callOK(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x33), ada, "")

	if status, _, body := call(rp.h, roomsDEL, "/v1/seat", ben, ""); status != http.StatusNoContent {
		t.Fatalf("revoke %d %s", status, body)
	}

	seen := roomsSeen(t, rp, ada)
	if got := memberSet(seen[shared.Chat]); len(got) != 1 || got[inst(0x11)] != "write" {
		t.Fatalf("shared keeps ada only: %v", got)
	}
	if _, ok := seen[kept.Chat]; ok {
		t.Fatal("ada is not in kept")
	}
	if _, err := rp.h.rooms.Meta(rp.serverID, solo.Chat); err == nil {
		t.Fatal("a group left empty must be deleted")
	}
	if _, err := rp.h.rooms.Meta(rp.serverID, directID(inst(0x11), inst(0x22))); err == nil {
		t.Fatal("the direct chat with a revoked seat must be deleted")
	}
	if _, err := rp.h.rooms.Meta(rp.serverID, directID(inst(0x22), inst(0x22))); err == nil {
		t.Fatal("the self-chat of a revoked seat must be deleted")
	}
	if _, err := rp.h.rooms.Meta(rp.serverID, directID(inst(0x11), inst(0x33))); err != nil {
		t.Fatalf("ada and chen's direct chat stays: %v", err)
	}
	if _, err := rp.h.rooms.Meta(rp.serverID, kept.Chat); err != nil {
		t.Fatalf("chen's group stays: %v", err)
	}
	callOK(t, rp.h, roomsGET, "/v1/channels/"+rp.serverID+"/"+generalChat+"/mirror", ada, "")
	if status, _, _ := call(rp.h, roomsGET, "/v1/rooms", ben, ""); status != http.StatusUnauthorized {
		t.Fatalf("a revoked seat is refused %d", status)
	}
}

// The sweep does not delete general, even though it has no stored members.
// Groups left empty are deleted; direct chats with an inactive seat are deleted.
func TestSweepRoomsDeletesByMembership(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	solo := roomCreate(t, rp, ben, "solo")
	callOK(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ada, "")
	inactiveBen := func(id string) bool { return id != inst(0x22) }

	if err := sweepRooms(rp.h.rooms, rp.serverID, inactiveBen); err != nil {
		t.Fatal(err)
	}
	if _, err := rp.h.rooms.Meta(rp.serverID, solo.Chat); err == nil {
		t.Fatal("solo has no members left")
	}
	if _, err := rp.h.rooms.Meta(rp.serverID, directID(inst(0x11), inst(0x22))); err == nil {
		t.Fatal("the direct chat has an inactive seat")
	}
	if _, err := rp.h.rooms.Meta(rp.serverID, generalChat); err != nil {
		t.Fatalf("general is never deleted: %v", err)
	}
}

func TestSweepRoomsReportsFailures(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	rp.seat(t, 0x11, "ada")
	all := func(string) bool { return true }

	real := reconcileStore
	t.Cleanup(func() { reconcileStore = real })
	reconcileStore = func(*channel.Store, func(string) bool) error { return errors.New("disk") }
	if err := sweepRooms(rp.h.rooms, rp.serverID, all); err == nil {
		t.Fatal("a failing reconcile of the rooms store must fail the sweep")
	}
	reconcileStore = real

	if err := rp.h.rooms.Close(); err != nil {
		t.Fatal(err)
	}
	if err := sweepRooms(rp.h.rooms, rp.serverID, all); err == nil {
		t.Fatal("a closed rooms store must fail the sweep")
	}
}

// Start-up stops when the rooms store cannot open, when general cannot be
// created, and when the rooms sweep fails.
func TestServeStopsWhenTheRoomsCannotStart(t *testing.T) {
	saveTeamSeams(t)
	openRooms, ensure := openRoomStore, ensureGeneralRoom
	t.Cleanup(func() { openRoomStore, ensureGeneralRoom = openRooms, ensure })

	openRoomStore = func(string, channel.Options) (*channel.Store, error) { return nil, errors.New("disk") }
	if _, _, err := waitServe(t, t.TempDir()); err == nil {
		t.Fatal("a rooms store that cannot open stops the server")
	}
	openRoomStore = openRooms

	ensureGeneralRoom = func(*channel.Store, string) error { return errors.New("disk") }
	if _, _, err := waitServe(t, t.TempDir()); err == nil {
		t.Fatal("a general room that cannot be created stops the server")
	}
	ensureGeneralRoom = ensure

	real := reconcileStore
	calls := 0
	reconcileStore = func(st *channel.Store, active func(string) bool) error {
		calls++
		if calls == 2 {
			return errors.New("disk")
		}
		return real(st, active)
	}
	if _, _, err := waitServe(t, t.TempDir()); err == nil {
		t.Fatal("a failing rooms sweep at start-up stops the server")
	}
}
