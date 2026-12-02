package team

import (
	"os"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// G1b item 5: with rooms present, the ordinary channel answers, and the hello
// body, are byte-identical to the base code's answers for the same state. The
// expected bytes were produced by the base tree (c8afc28) with the same
// scenario file; see testdata/golden/channels-base.txt.

func goldenWant(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/golden/channels-base.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestGoldenOrdinaryAnswersMatchTheBaseWithoutRooms(t *testing.T) {
	p := newParty(t, channel.Options{})
	if got, want := goldenScenario(t, p, nil), goldenWant(t); got != want {
		t.Fatalf("answers differ from base\n got: %s\nwant: %s", got, want)
	}
}

func TestGoldenOrdinaryAnswersMatchTheBaseWithRooms(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	withRooms := func(ada, ben string) {
		seminar := roomCreate(t, rp, ada, "seminar")
		callOK(t, rp.h, roomsPUT, "/v1/rooms/"+seminar.Chat+"/membership", ben, "")
		callOK(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ada, "")
		callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ben, "")
	}
	if got, want := goldenScenario(t, rp.party, withRooms), goldenWant(t); got != want {
		t.Fatalf("answers with rooms differ from base\n got: %s\nwant: %s", got, want)
	}
}
