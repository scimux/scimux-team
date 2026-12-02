package team

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// G1b item 2: every room object carries the usage object. GET /v1/rooms carries
// it for the rooms the caller has joined. Ordinary channels never carry it.

// roomsUsage answers GET /v1/channels?rooms=1 for token, keyed by chat.
func roomsUsage(t *testing.T, rp *roomParty, token string) map[string]roomJSON {
	t.Helper()
	var resp channelsRoomsResp
	if err := json.Unmarshal([]byte(callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", token, "")), &resp); err != nil {
		t.Fatal(err)
	}
	out := map[string]roomJSON{}
	for _, c := range resp.Channels {
		out[c.Chat] = c
	}
	return out
}

func TestRoomUsageIsExactAfterPostsUploadsAndRestart(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	chen := rp.seat(t, 0x33, "chen")
	room := roomCreate(t, rp, ada, "seminar")
	if room.Usage == nil || room.Usage.LogBytes != 0 || room.Usage.LogMax != 256<<20 || room.Usage.BlobMax != 256<<20 || room.Usage.BlobsMax != 4096 {
		t.Fatalf("a new room's usage %+v", room.Usage)
	}
	base := "/v1/channels/" + rp.serverID + "/" + room.Chat
	gen := roomGeneration(t, rp.h, base, ada)
	callOK(t, rp.h, roomsPOST, base+"/comments", ada, `{"generation":"`+gen+`","entries":[{"key":"a","body":{"n":1}},{"key":"b","body":{"n":2}}]}`)
	logInfo, err := os.Stat(filepath.Join(rp.roomsDir, "channels", rp.serverID, room.Chat, "comments.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat+"/membership", ben, "")
	callOK(t, rp.h, roomsPUT, base+"/blobs/"+roomBlobID("hello"), ada, "hello")
	callOK(t, rp.h, roomsPUT, base+"/blobs/"+roomBlobID("world"), ben, "world")
	callOK(t, rp.h, roomsPUT, base+"/blobs/"+roomBlobID("hello"), ada, "hello")

	want := usageJSON{LogBytes: logInfo.Size(), LogMax: 256 << 20, BlobBytes: 10, BlobMax: 256 << 20, Blobs: 2, BlobsMax: 4096}
	if got := roomsUsage(t, rp, ada)[room.Chat].Usage; got == nil || *got != want {
		t.Fatalf("after posts and uploads: %+v, want %+v", got, want)
	}
	if err := rp.h.rooms.Close(); err != nil {
		t.Fatal(err)
	}
	rp.openRooms(t, channel.Options{})
	if got := roomsUsage(t, rp, ada)[room.Chat].Usage; got == nil || *got != want {
		t.Fatalf("after a restart: %+v, want %+v", got, want)
	}

	// GET /v1/rooms: usage for the rooms ada has joined (general and seminar),
	// none for music, which she has not joined.
	music := roomCreate(t, rp, chen, "music")
	var list struct {
		Rooms []roomJSON `json:"rooms"`
	}
	if err := json.Unmarshal([]byte(callOK(t, rp.h, roomsGET, "/v1/rooms", ada, "")), &list); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range list.Rooms {
		seen[r.Chat] = true
		switch r.Chat {
		case room.Chat:
			if r.Usage == nil || *r.Usage != want {
				t.Fatalf("joined room in GET /v1/rooms: %+v", r.Usage)
			}
		case generalChat:
			if r.Usage == nil || r.Usage.LogMax != 256<<20 {
				t.Fatalf("general is joined and carries usage: %+v", r.Usage)
			}
		}
	}
	// music is listed for every seat (D-f), but ada has not joined it: no usage.
	if !seen[music.Chat] {
		t.Fatal("GET /v1/rooms lists every group for every seat")
	}
	for _, r := range list.Rooms {
		if r.Chat == music.Chat && r.Usage != nil {
			t.Fatalf("a group the caller has not joined carries no usage: %+v", r.Usage)
		}
	}
	rp.create(t, ada, inst(0x11), "main", "title-main")
	if main := roomsUsage(t, rp, ada)["main"]; main.Usage != nil {
		t.Fatalf("an ordinary channel carries no usage: %+v", main.Usage)
	}
}

func TestRoomUsageReadFailuresAreInternal(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	room := roomCreate(t, rp, ada, "seminar")
	restore := roomUsageOf
	t.Cleanup(func() { roomUsageOf = restore })
	roomUsageOf = func(*channel.Store, string, string) (channel.Usage, error) {
		return channel.Usage{}, errors.New("disk")
	}
	expectInternal(t, rp.h, roomsGET, "/v1/channels?rooms=1", ada, "")
	expectInternal(t, rp.h, roomsGET, "/v1/rooms", ada, "")
	expectInternal(t, rp.h, roomsPOST, "/v1/rooms", ada, `{"title":"other"}`)
	expectInternal(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat, ada, `{"title":"renamed"}`)
	expectInternal(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat+"/membership", ben, "")
	expectInternal(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ada, "")
}
