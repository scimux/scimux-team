package team

import (
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// R1: a new group never takes the chat ID of a room that exists. A draw that
// collides is redrawn; a room that cannot be read at that ID is a 500, and it
// is not overwritten.

func TestCreateRedrawsAChatIDThatExists(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	a := []byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0}
	b := []byte{0x21, 0x43, 0x65, 0x87, 0xa9, 0xcb, 0xed, 0x0f}
	rp.h.entropy = &chunkReader{a, a, b}

	first := roomCreate(t, rp, ada, "first")
	second := roomCreate(t, rp, ada, "second")
	if first.Chat != hex.EncodeToString(a) || second.Chat != hex.EncodeToString(b) {
		t.Fatalf("chats %s and %s, want %s and %s", first.Chat, second.Chat, hex.EncodeToString(a), hex.EncodeToString(b))
	}
	if got := roomsSeen(t, rp, ada)[first.Chat]; got.Title != "first" {
		t.Fatalf("the first room keeps its title: %+v", got)
	}
}

func TestCreateRefusesAnUnreadableRoomAtTheDrawnID(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	a := []byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0}
	// The damage is planted before the store's first scan, as after a restart.
	if err := rp.h.rooms.Close(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(rp.roomsDir, "channels", rp.serverID, hex.EncodeToString(a))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "channel.json"), []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	rp.openRooms(t, channel.Options{})
	rp.h.entropy = &chunkReader{a}
	if status, _, body := call(rp.h, http.MethodPost, "/v1/rooms", ada, `{"title":"fresh"}`); status != http.StatusInternalServerError {
		t.Fatalf("a damaged room at the drawn ID %d %s, want 500", status, body)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "channel.json")); string(data) != "{damaged" {
		t.Fatal("the damaged room was overwritten")
	}
}
