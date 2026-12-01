package team

import (
	"net/http"
	"strings"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// A member removed while the rename body is read is refused: the gate runs
// again after the body (pinning, G1c R3).
func TestRenameRefusesAMemberRemovedWhileTheBodyIsRead(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	room := roomCreate(t, rp, ada, "seminar")
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat+"/membership", ben, "")
	left := &readHook{
		r: strings.NewReader(`{"title":"renamed"}`),
		hook: func() {
			_ = rp.h.rooms.RemoveMember(rp.serverID, room.Chat, inst(0x22))
		},
	}
	if status, _, body := callReader(rp.h, roomsPUT, "/v1/rooms/"+room.Chat, ben, left); status != http.StatusNotFound {
		t.Fatalf("a removed member renames %d %s, want 404", status, body)
	}
	if got := roomsSeen(t, rp, ada)[room.Chat]; got.Title != "seminar" {
		t.Fatalf("the title did not change: %+v", got)
	}
}
