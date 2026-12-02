package team

import (
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// G1b item 6: a base server opens the ordinary channel store on a state
// directory that has rooms/. Its open and reconcile must leave rooms/ and every
// file in it untouched, and nothing of the rooms is lost on the way back.
func TestBaseChannelStoreLeavesRoomsUntouched(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	seminar := roomCreate(t, rp, ada, "seminar")
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+seminar.Chat+"/membership", ben, "")
	callOK(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ada, "")
	callOK(t, rp.h, roomsPUT, "/v1/channels/"+rp.serverID+"/"+seminar.Chat+"/blobs/"+roomBlobID("hello"), ada, "hello")
	rp.party.create(t, ada, inst(0x11), "main", "title-main")
	if err := rp.h.rooms.Close(); err != nil {
		t.Fatal(err)
	}
	before := treeHash(t, rp.roomsDir)

	// The base code path: the ordinary store on the state directory, reconciled
	// with every seat treated as gone, which removes all ordinary channels.
	base, err := channel.Open(rp.dir, channel.Options{Now: fixedNow, Entropy: &seqReader{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := base.Reconcile(func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}
	if after := treeHash(t, rp.roomsDir); after != before {
		t.Fatal("the base store changed rooms/")
	}
	// The rooms are still there for the branch binary.
	rp.openRooms(t, channel.Options{})
	if got := callOK(t, rp.h, roomsGET, "/v1/rooms", ada, ""); len(got) == 0 {
		t.Fatal("rooms are gone")
	}
}
