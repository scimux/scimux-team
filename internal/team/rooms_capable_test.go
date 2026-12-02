package team

import (
	"encoding/json"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// G1b item 4: the server remembers which seats have asked for rooms since it
// started (exactly rooms=1), and GET /v1/rooms reports the registered ones as
// capable_seats, sorted. Revoked seats drop out.

func capableOf(t *testing.T, rp *roomParty, token string) []string {
	t.Helper()
	var got struct {
		CapableSeats []string `json:"capable_seats"`
	}
	if err := json.Unmarshal([]byte(callOK(t, rp.h, roomsGET, "/v1/rooms", token, "")), &got); err != nil {
		t.Fatal(err)
	}
	if got.CapableSeats == nil {
		t.Fatal("capable_seats is always present")
	}
	return got.CapableSeats
}

func TestCapableSeatsAreTheOnesThatAskedForRooms(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	chen := rp.seat(t, 0x33, "chen")
	if got := capableOf(t, rp, ada); len(got) != 0 {
		t.Fatalf("nobody has asked yet: %v", got)
	}
	callOK(t, rp.h, roomsGET, "/v1/channels?rooms=2", chen, "")
	callOK(t, rp.h, roomsGET, "/v1/channels", chen, "")
	callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ben, "")
	callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ben, "")
	want := []string{inst(0x22)}
	if got := capableOf(t, rp, ada); len(got) != 1 || got[0] != want[0] {
		t.Fatalf("only ben asked with rooms=1: %v", got)
	}
	callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ada, "")
	if got := capableOf(t, rp, ada); len(got) != 2 || got[0] != inst(0x11) || got[1] != inst(0x22) {
		t.Fatalf("sorted, both asked: %v", got)
	}
	// A revoked seat drops out of the list.
	if status, _, body := call(rp.h, roomsDEL, "/v1/seat", ben, ""); status != 204 {
		t.Fatalf("revoke %d %s", status, body)
	}
	if got := capableOf(t, rp, ada); len(got) != 1 || got[0] != inst(0x11) {
		t.Fatalf("revoked seats are not reported: %v", got)
	}
}
