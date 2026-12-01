package team

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// roomJSON is the channel object a room answers with (plan §2.2, D-g).
type roomJSON struct {
	Owner      string            `json:"owner"`
	Chat       string            `json:"chat"`
	Title      string            `json:"title"`
	Generation string            `json:"generation"`
	Access     string            `json:"access"`
	Kind       string            `json:"kind"`
	Members    *[]channel.Member `json:"members"`
	RenamedBy  string            `json:"renamed_by"`
	RenamedAt  string            `json:"renamed_at"`
	Usage      *usageJSON        `json:"usage"`
}

// mirrorGen is the part of a log answer the tests read: the generation.
type mirrorGen struct {
	Generation string `json:"generation"`
}

// roomGeneration reads a room's generation from its mirror answer.
func roomGeneration(t *testing.T, h http.Handler, base, token string) string {
	t.Helper()
	var r mirrorGen
	if err := json.Unmarshal([]byte(callOK(t, h, http.MethodGet, base+"/mirror", token, "")), &r); err != nil {
		t.Fatal(err)
	}
	return r.Generation
}

// roomParty is a party whose rooms live in a second store under <state>/rooms.
type roomParty struct {
	*party
	serverID string
	roomsDir string
	seed     byte
}

func newRoomParty(t *testing.T, opts channel.Options) *roomParty {
	t.Helper()
	p := newParty(t, opts)
	roomsDir := filepath.Join(p.dir, "rooms")
	if err := os.Mkdir(roomsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rp := &roomParty{party: p, serverID: p.reg.Server().ID, roomsDir: roomsDir}
	rp.openRooms(t, opts)
	if err := ensureGeneral(p.h.rooms, rp.serverID); err != nil {
		t.Fatal(err)
	}
	return rp
}

// openRooms opens the rooms store again on the same directory, as a restart does.
func (rp *roomParty) openRooms(t *testing.T, opts channel.Options) {
	t.Helper()
	rooms, err := channel.Open(rp.roomsDir, channel.Options{Now: fixedNow, Entropy: &seqReader{n: 7}, MaxChannelsPerOwner: opts.MaxChannelsPerOwner})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rooms.Close() })
	rp.h.rooms = rooms
	rp.h.roomsDir = rp.roomsDir
	// Each reopen draws group IDs from a new sequence, so a reopened store never
	// issues an ID that an earlier store already made.
	rp.seed += 97
	rp.h.entropy = &seqReader{n: rp.seed}
}

// chunkReader returns one fixed chunk per Read, so a test controls each draw.
type chunkReader [][]byte

func (c *chunkReader) Read(p []byte) (int, error) {
	if len(*c) == 0 {
		return 0, errors.New("out of chunks")
	}
	n := copy(p, (*c)[0])
	*c = (*c)[1:]
	return n, nil
}

func TestKindOfAndDirectID(t *testing.T) {
	cases := []struct{ chat, want string }{
		{generalChat, kindGeneral},
		{"d" + strings.Repeat("1", 15), kindDirect},
		{"0123456789abcdef", kindGroup},
		{"d000", kindGroup},
		{"d" + strings.Repeat("1", 16), kindGroup},
	}
	for _, c := range cases {
		if got := kindOf(c.chat); got != c.want {
			t.Errorf("kindOf(%q) = %q, want %q", c.chat, got, c.want)
		}
	}
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	sum := sha256.Sum256([]byte(a + b))
	want := "d" + hex.EncodeToString(sum[:])[:15]
	if got := directID(a, b); got != want {
		t.Fatalf("directID(a,b) = %q, want %q", got, want)
	}
	if got := directID(b, a); got != want {
		t.Fatalf("directID(b,a) = %q, want %q (order must not matter)", got, want)
	}
	self := sha256.Sum256([]byte(a + a))
	if got, want := directID(a, a), "d"+hex.EncodeToString(self[:])[:15]; got != want {
		t.Fatalf("directID(a,a) = %q, want %q", got, want)
	}
	if len(want) != 16 || kindOf(want) != kindDirect {
		t.Fatalf("direct ID %q is not a direct chat ID", want)
	}
}

func TestGroupIDRedrawsDAndZeros(t *testing.T) {
	src := &chunkReader{
		{0xd0, 0, 0, 0, 0, 0, 0, 0},
		{0, 0, 0, 0, 0, 0, 0, 0},
		{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0},
	}
	got, err := newGroupID(src)
	if err != nil {
		t.Fatal(err)
	}
	if got != "123456789abcdef0" || kindOf(got) != kindGroup {
		t.Fatalf("group ID %q, want the third draw", got)
	}
	if _, err := newGroupID(&chunkReader{}); err == nil {
		t.Fatal("a failing entropy source must fail the group ID")
	}
}

func TestValidRoomTitle(t *testing.T) {
	cases := []struct {
		title string
		want  bool
	}{
		{"a", true},
		{strings.Repeat("a", 80), true},
		{strings.Repeat("a", 81), false},
		{strings.Repeat("é", 40), true},
		{strings.Repeat("é", 41), false},
		{"", false},
		{" a", false},
		{"a ", false},
		{"a\tb", false},
		{"x\x01", false},
		{"\xff", false},
		{"journal club", true},
	}
	for _, c := range cases {
		if got := validRoomTitle(c.title); got != c.want {
			t.Errorf("validRoomTitle(%q) = %v, want %v", c.title, got, c.want)
		}
	}
}

func TestGeneralRoomIsOpenToEverySeat(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben") // registered after the room exists
	base := "/v1/channels/" + rp.serverID + "/" + generalChat

	gen := roomGeneration(t, rp.h, base, ben)
	body := `{"generation":"` + gen + `","entries":[{"key":"k1","body":{"n":1}}]}`
	callOK(t, rp.h, http.MethodPost, base+"/comments", ben, body)
	if got := callOK(t, rp.h, http.MethodGet, base+"/comments", ada, ""); !strings.Contains(got, `"k1"`) {
		t.Fatalf("ada does not read ben's comment: %s", got)
	}
	callOK(t, rp.h, http.MethodGet, base+"/mirror", ada, "")

	data := []byte("hello")
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:])
	if status, _, body := call(rp.h, http.MethodPut, base+"/blobs/"+id, ada, "hello"); status != http.StatusCreated {
		t.Fatalf("blob put %d %s", status, body)
	}
	if status, _, _ := call(rp.h, http.MethodGet, base+"/blobs/"+id, ben, ""); status != http.StatusOK {
		t.Fatalf("blob get %d", status)
	}
}

func TestGeneralRoomRefusesMirrorAndStructuralWrites(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	base := "/v1/channels/" + rp.serverID + "/" + generalChat
	gen := roomGeneration(t, rp.h, base, ada)
	entries := `{"generation":"` + gen + `","entries":[{"key":"m","body":{}}]}`

	cases := []struct {
		name, method, path, body string
	}{
		{"mirror append", http.MethodPost, base + "/mirror", entries},
		{"put channel", http.MethodPut, base, `{"title":"other"}`},
		{"delete channel", http.MethodDelete, base + "?generation=" + gen, ""},
		{"put members", http.MethodPut, base + "/members", `{"members":[]}`},
		{"leave", http.MethodDelete, base + "/membership", ""},
	}
	for _, c := range cases {
		status, _, body := call(rp.h, c.method, c.path, ada, c.body)
		if status != http.StatusForbidden || string(body) != `{"error":"forbidden"}` {
			t.Errorf("%s: %d %s, want 403 forbidden", c.name, status, body)
		}
	}
}

func TestGeneralRoomSurvivesARestart(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	base := "/v1/channels/" + rp.serverID + "/" + generalChat
	before := callOK(t, rp.h, http.MethodGet, base+"/mirror", ada, "")
	if err := rp.h.rooms.Close(); err != nil {
		t.Fatal(err)
	}
	rp.openRooms(t, channel.Options{})
	if err := ensureGeneral(rp.h.rooms, rp.serverID); err != nil {
		t.Fatal(err)
	}
	if after := callOK(t, rp.h, http.MethodGet, base+"/mirror", ada, ""); after != before {
		t.Fatalf("general changed across a restart:\n%s\n%s", before, after)
	}
}

func TestEnsureGeneralIsIdempotentAndReportsAClosedStore(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	base := "/v1/channels/" + rp.serverID + "/" + generalChat
	before := callOK(t, rp.h, http.MethodGet, base+"/mirror", ada, "")
	if err := ensureGeneral(rp.h.rooms, rp.serverID); err != nil {
		t.Fatal(err)
	}
	if after := callOK(t, rp.h, http.MethodGet, base+"/mirror", ada, ""); after != before {
		t.Fatal("a second start changed general")
	}
	closed, err := channel.Open(t.TempDir(), channel.Options{})
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	if err := ensureGeneral(closed, rp.serverID); err == nil {
		t.Fatal("a closed store must fail the start-up check")
	}
}

func TestRoomsWithoutAStoreAreInternal(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	rp.h.rooms = nil
	base := "/v1/channels/" + rp.serverID + "/" + generalChat
	expectInternal(t, rp.h, http.MethodGet, base+"/mirror", ada, "")
}

func TestHelloAdvertisesRooms(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	status, hdr, body := call(rp.h, http.MethodGet, "/v1/hello", "", "")
	if status != http.StatusOK || hdr.Get("Scimux-Rooms") != "1" {
		t.Fatalf("hello %d rooms=%q %s", status, hdr.Get("Scimux-Rooms"), body)
	}
}
