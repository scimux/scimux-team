package team

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// Pinning and coverage tests: they pass against the implementation. Each one
// makes a store, a seam or a file fail at a point the other tests do not reach.

func TestRoomRoutesAnswerInternalWhenTheStoreIsClosed(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	room := roomCreate(t, rp, ada, "seminar")
	if err := rp.h.rooms.Close(); err != nil {
		t.Fatal(err)
	}
	expectInternal(t, rp.h, http.MethodGet, "/v1/rooms", ada, "")
	expectInternal(t, rp.h, http.MethodPost, "/v1/rooms", ada, `{"title":"other"}`)
	expectInternal(t, rp.h, http.MethodGet, "/v1/channels?rooms=1", ada, "")
	expectInternal(t, rp.h, http.MethodPut, "/v1/direct/"+inst(0x22), ada, "")
	expectInternal(t, rp.h, http.MethodPut, "/v1/rooms/"+room.Chat+"/membership", ben, "")
	// A seat that is not the owner learns nothing of a damaged room: not found.
	if status, _, body := call(rp.h, http.MethodPut, "/v1/rooms/"+room.Chat, ben, `{"title":"x"}`); status != http.StatusNotFound {
		t.Fatalf("rename on a closed store %d %s", status, body)
	}
}

func TestRoomRoutesAnswerInternalWithoutARoomsStore(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	room := roomCreate(t, rp, ada, "seminar")
	rp.h.rooms = nil
	expectInternal(t, rp.h, http.MethodGet, "/v1/rooms", ada, "")
	expectInternal(t, rp.h, http.MethodPost, "/v1/rooms", ada, `{"title":"other"}`)
	expectInternal(t, rp.h, http.MethodGet, "/v1/channels?rooms=1", ada, "")
	expectInternal(t, rp.h, http.MethodPut, "/v1/direct/"+inst(0x22), ada, "")
	expectInternal(t, rp.h, http.MethodPut, "/v1/rooms/"+room.Chat+"/membership", ada, "")
	expectInternal(t, rp.h, http.MethodPut, "/v1/rooms/"+room.Chat, ada, `{"title":"x"}`)
}

func TestRoomSeamFailuresAreInternal(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	room := roomCreate(t, rp, ada, "seminar")

	put := putRoomTitle
	t.Cleanup(func() { putRoomTitle = put })
	putRoomTitle = func(*channel.Store, string, string, string) (channel.Info, error) {
		return channel.Info{}, errors.New("disk")
	}
	expectInternal(t, rp.h, http.MethodPut, "/v1/rooms/"+room.Chat, ada, `{"title":"x"}`)
	expectInternal(t, rp.h, http.MethodPut, "/v1/direct/"+inst(0x22), ben, "")
	putRoomTitle = put

	marshal := marshalJSON
	t.Cleanup(func() { marshalJSON = marshal })
	marshalJSON = func(any) ([]byte, error) { return nil, errors.New("marshal") }
	// The stamp cannot be encoded, but the title changed: the rename answers 200 (F2).
	if status, _, body := call(rp.h, http.MethodPut, "/v1/rooms/"+room.Chat, ada, `{"title":"x"}`); status != http.StatusOK || !strings.Contains(string(body), `"title":"x"`) {
		t.Fatalf("rename with an unencodable stamp %d %s", status, body)
	}
	marshalJSON = marshal

	rp.h.entropy = &chunkReader{}
	expectInternal(t, rp.h, http.MethodPost, "/v1/rooms", ada, `{"title":"fresh"}`)
}

func TestStampFileDamageAndWriteFailures(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	room := roomCreate(t, rp, ada, "seminar")

	// renames.json as a directory: it cannot be read, so there are no stamps.
	stamps := filepath.Join(rp.roomsDir, "renames.json")
	if err := os.Mkdir(stamps, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := loadStamps(rp.roomsDir); len(got) != 0 {
		t.Fatalf("an unreadable file gives no stamps: %v", got)
	}
	if err := os.Remove(stamps); err != nil {
		t.Fatal(err)
	}

	if err := writeStamps(filepath.Join(rp.roomsDir, "missing"), []byte("{}")); err == nil {
		t.Fatal("writing into a missing directory fails")
	}
	if err := os.Mkdir(stamps, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeStamps(rp.roomsDir, []byte("{}")); err == nil {
		t.Fatal("a directory where the file goes makes the rename fail")
	}
	if err := os.Remove(stamps); err != nil {
		t.Fatal(err)
	}
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat, ada, `{"title":"seminar 2"}`)
}

func TestServeStopsWhenTheRoomsDirectoryIsAFile(t *testing.T) {
	saveTeamSeams(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rooms"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := waitServe(t, dir); err == nil {
		t.Fatal("a rooms path that is a file stops the server")
	}
}

// A seat revoked while its body is read is refused before anything is written.
func TestRoomBodiesRefuseARevokedSeat(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	room := roomCreate(t, rp, ada, "seminar")
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat+"/membership", ben, "")

	chen := rp.seat(t, 0x33, "chen")
	create := &readHook{r: strings.NewReader(`{"title":"fresh"}`), hook: func() { _, _ = rp.reg.RevokeSeat(inst(0x33)) }}
	if status, _, body := callReader(rp.h, roomsPOST, "/v1/rooms", chen, create); status != http.StatusUnauthorized {
		t.Fatalf("create after revoke %d %s", status, body)
	}
	rename := &readHook{r: strings.NewReader(`{"title":"renamed"}`), hook: func() { _, _ = rp.reg.RevokeSeat(inst(0x22)) }}
	if status, _, body := callReader(rp.h, roomsPUT, "/v1/rooms/"+room.Chat, ben, rename); status != http.StatusUnauthorized {
		t.Fatalf("rename after revoke %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsPUT, "/v1/rooms/"+room.Chat, ada, `{"title":"x","extra":1}`); status != http.StatusBadRequest {
		t.Fatalf("malformed rename body %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsPUT, "/v1/rooms/"+room.Chat+"/membership", "", ""); status != http.StatusUnauthorized {
		t.Fatalf("join without a token %d %s", status, body)
	}
	if got := roomsSeen(t, rp, ada)[room.Chat]; got.Title != "seminar" {
		t.Fatalf("nothing was renamed or created: %+v", got)
	}
}

func TestNewGroupIDDrawsFromCryptoWhenNoSourceIsGiven(t *testing.T) {
	id, err := newGroupID(nil)
	if err != nil || len(id) != 16 || kindOf(id) != kindGroup {
		t.Fatalf("crypto draw %q %v", id, err)
	}
}
