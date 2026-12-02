package team

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

const (
	roomsPOST = http.MethodPost
	roomsGET  = http.MethodGet
	roomsPUT  = http.MethodPut
	roomsDEL  = http.MethodDelete
)

type roomListResp struct {
	Rooms []struct {
		Chat        string `json:"chat"`
		Title       string `json:"title"`
		Kind        string `json:"kind"`
		CreatedAt   string `json:"created_at"`
		MemberCount int    `json:"member_count"`
		Joined      bool   `json:"joined"`
	} `json:"rooms"`
}

type channelsRoomsResp struct {
	Channels []roomJSON `json:"channels"`
}

type stampJSON struct {
	By string `json:"by"`
	At string `json:"at"`
}

// roomCreate makes a group and returns its channel object.
func roomCreate(t *testing.T, rp *roomParty, token, title string) roomJSON {
	t.Helper()
	status, _, body := call(rp.h, roomsPOST, "/v1/rooms", token, `{"title":"`+title+`"}`)
	if status != http.StatusCreated {
		t.Fatalf("create %q %d %s", title, status, body)
	}
	var v roomJSON
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// roomsSeen answers GET /v1/channels?rooms=1 for token, keyed by chat.
func roomsSeen(t *testing.T, rp *roomParty, token string) map[string]roomJSON {
	t.Helper()
	var resp channelsRoomsResp
	if err := json.Unmarshal([]byte(callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", token, "")), &resp); err != nil {
		t.Fatal(err)
	}
	out := map[string]roomJSON{}
	for _, c := range resp.Channels {
		if c.Owner == rp.serverID {
			out[c.Chat] = c
		}
	}
	return out
}

// blobID is the SHA-256 name a blob must carry.
func roomBlobID(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

func memberSet(v roomJSON) map[string]string {
	out := map[string]string{}
	if v.Members != nil {
		for _, m := range *v.Members {
			out[m.Seat] = m.Access
		}
	}
	return out
}

func TestCreateRoomRules(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	if status, _, body := call(rp.h, roomsPOST, "/v1/rooms", "", `{"title":"x"}`); status != http.StatusUnauthorized {
		t.Fatalf("no token %d %s", status, body)
	}
	bad := []string{
		`{"title":""}`, `{"title":" seminar"}`, `{"title":"seminar "}`, `{"title":"a\tb"}`,
		`{"title":"\u0001"}`, `{"title":"` + strings.Repeat("a", 81) + `"}`, `{}`, `{"title":"x","extra":1}`,
	}
	for _, b := range bad {
		if status, _, body := call(rp.h, roomsPOST, "/v1/rooms", ada, b); status != http.StatusBadRequest || string(body) != `{"error":"bad_request"}` {
			t.Errorf("%s: %d %s, want 400", b, status, body)
		}
	}
	room := roomCreate(t, rp, ada, "seminar")
	if room.Kind != kindGroup || room.Access != "write" || room.Owner != rp.serverID || room.Title != "seminar" || room.Generation == "" || kindOf(room.Chat) != kindGroup {
		t.Fatalf("created room %+v", room)
	}
	if got := memberSet(room); len(got) != 1 || got[inst(0x11)] != "write" {
		t.Fatalf("creator is the only member with write, got %v", got)
	}
	for _, title := range []string{"SEMINAR", "general"} {
		if status, _, body := call(rp.h, roomsPOST, "/v1/rooms", ben, `{"title":"`+title+`"}`); status != http.StatusConflict || string(body) != `{"error":"title_taken"}` {
			t.Errorf("%s: %d %s, want 409 title_taken", title, status, body)
		}
	}
	roomCreate(t, rp, ben, "journal club")
	roomCreate(t, rp, ben, strings.Repeat("a", 80))
}

func TestCreateRoomHonoursTheStoreLimit(t *testing.T) {
	rp := newRoomParty(t, channel.Options{MaxChannelsPerOwner: 2})
	ada := rp.seat(t, 0x11, "ada")
	roomCreate(t, rp, ada, "one")
	if status, _, body := call(rp.h, roomsPOST, "/v1/rooms", ada, `{"title":"two"}`); status != http.StatusInsufficientStorage || string(body) != `{"error":"quota"}` {
		t.Fatalf("over the limit %d %s", status, body)
	}
}

func TestCreateRoomStoreFailuresAreInternal(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")

	restore := putRoomTitle
	t.Cleanup(func() { putRoomTitle = restore })
	putRoomTitle = func(*channel.Store, string, string, string) (channel.Info, error) {
		return channel.Info{}, fmt.Errorf("disk")
	}
	expectInternal(t, rp.h, roomsPOST, "/v1/rooms", ada, `{"title":"seminar"}`)
	putRoomTitle = restore

	restoreMembers := setRoomMembers
	t.Cleanup(func() { setRoomMembers = restoreMembers })
	setRoomMembers = func(*channel.Store, string, string, []channel.Member) (channel.Info, error) {
		return channel.Info{}, fmt.Errorf("disk")
	}
	expectInternal(t, rp.h, roomsPOST, "/v1/rooms", ada, `{"title":"seminar"}`)
	setRoomMembers = restoreMembers
	// The half-made room was removed, so its title is free again.
	roomCreate(t, rp, ada, "seminar")

	if err := rp.h.rooms.Close(); err != nil {
		t.Fatal(err)
	}
	expectInternal(t, rp.h, roomsPOST, "/v1/rooms", ada, `{"title":"other"}`)
}

func TestListRoomsIsGeneralFirstWithoutDirectChats(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	rp.seat(t, 0x33, "chen")
	rp.seat(t, 0x44, "dana")
	roomCreate(t, rp, ada, "seminar")
	roomCreate(t, rp, ben, "Journal club")
	if status, _, body := call(rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ada, ""); status != http.StatusCreated {
		t.Fatalf("direct %d %s", status, body)
	}

	var got roomListResp
	if err := json.Unmarshal([]byte(callOK(t, rp.h, roomsGET, "/v1/rooms", ben, "")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Rooms) != 3 {
		t.Fatalf("rooms %+v, want general, Journal club, seminar", got.Rooms)
	}
	gen := got.Rooms[0]
	if gen.Chat != generalChat || gen.Kind != kindGeneral || gen.Title != "general" || gen.MemberCount != 4 || !gen.Joined {
		t.Fatalf("general entry %+v", gen)
	}
	if got.Rooms[1].Title != "Journal club" || got.Rooms[1].MemberCount != 1 || !got.Rooms[1].Joined || got.Rooms[1].Kind != kindGroup {
		t.Fatalf("second entry %+v", got.Rooms[1])
	}
	if got.Rooms[2].Title != "seminar" || got.Rooms[2].Joined || got.Rooms[2].MemberCount != 1 {
		t.Fatalf("third entry %+v (ben has not joined seminar)", got.Rooms[2])
	}
	if status, _, _ := call(rp.h, roomsGET, "/v1/rooms", "", ""); status != http.StatusUnauthorized {
		t.Fatalf("list without a token %d", status)
	}
	if status, _, _ := call(rp.h, http.MethodHead, "/v1/rooms", ben, ""); status != http.StatusNotFound {
		t.Fatalf("HEAD %d, want 404", status)
	}
}

func TestChannelsRoomsQueryListsTheCallersRooms(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	chen := rp.seat(t, 0x33, "chen")
	p := rp.party
	p.create(t, ada, inst(0x11), "main", "title-main")
	seminar := roomCreate(t, rp, ada, "seminar")
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+seminar.Chat+"/membership", ben, "")
	status, _, body := call(rp.h, roomsPUT, "/v1/direct/"+inst(0x33), ada, "")
	if status != http.StatusCreated {
		t.Fatalf("direct %d %s", status, body)
	}

	plain := callOK(t, rp.h, roomsGET, "/v1/channels", ada, "")
	if strings.Contains(plain, `"kind"`) || strings.Contains(plain, seminar.Chat) || strings.Contains(plain, generalChat) {
		t.Fatalf("without rooms=1 the answer must not change: %s", plain)
	}
	for _, q := range []string{"rooms=2", "rooms=", "rooms=1&rooms=1"} {
		if got := callOK(t, rp.h, roomsGET, "/v1/channels?"+q, ada, ""); got != plain {
			t.Fatalf("%s must be ignored:\n%s\n%s", q, got, plain)
		}
	}

	var resp channelsRoomsResp
	if err := json.Unmarshal([]byte(callOK(t, rp.h, roomsGET, "/v1/channels?rooms=1", ada, "")), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Channels) < 4 || resp.Channels[0].Chat != "main" {
		t.Fatalf("ordinary channels come first: %+v", resp.Channels)
	}
	rooms := resp.Channels[1:]
	if rooms[0].Chat != generalChat || rooms[0].Kind != kindGeneral || rooms[0].Access != "write" || rooms[0].Members != nil {
		t.Fatalf("general first, no members: %+v", rooms[0])
	}
	chats := []string{}
	for _, r := range rooms[1:] {
		chats = append(chats, r.Chat)
	}
	if !sort.StringsAreSorted(chats) {
		t.Fatalf("rooms after general are ordered by chat: %v", chats)
	}
	seen := roomsSeen(t, rp, ada)
	if got := memberSet(seen[seminar.Chat]); got[inst(0x11)] != "write" || got[inst(0x22)] != "write" || len(got) != 2 {
		t.Fatalf("every member sees the members: %v", got)
	}
	if _, ok := seen[generalChat]; !ok {
		t.Fatal("general is listed for every seat")
	}
	chenSeen := roomsSeen(t, rp, chen)
	if _, ok := chenSeen[seminar.Chat]; ok {
		t.Fatal("a stranger does not see seminar")
	}
	if chenSeen[generalChat].Kind != kindGeneral {
		t.Fatal("general is visible to chen")
	}
	for _, c := range chenSeen {
		if c.Kind == kindDirect && memberSet(c)[inst(0x33)] == "" {
			t.Fatal("chen sees a direct chat it is not in")
		}
	}
}

func TestRenameRoomStampsAndPersists(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	chen := rp.seat(t, 0x33, "chen")
	room := roomCreate(t, rp, ada, "seminar")
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat+"/membership", ben, "")
	path := "/v1/rooms/" + room.Chat

	var renamed roomJSON
	if err := json.Unmarshal([]byte(callOK(t, rp.h, roomsPUT, path, ben, `{"title":"seminar 2"}`)), &renamed); err != nil {
		t.Fatal(err)
	}
	if renamed.Title != "seminar 2" || renamed.RenamedBy != inst(0x22) || !strings.HasSuffix(renamed.RenamedAt, "Z") {
		t.Fatalf("renamed %+v", renamed)
	}
	if got := roomsSeen(t, rp, ada)[room.Chat]; got.Title != "seminar 2" || got.RenamedBy != inst(0x22) {
		t.Fatalf("ada sees the stamp: %+v", got)
	}
	if status, _, body := call(rp.h, roomsPUT, path, chen, `{"title":"nope"}`); status != http.StatusNotFound {
		t.Fatalf("stranger %d %s, want 404", status, body)
	}
	if status, _, body := call(rp.h, roomsPUT, path, ben, `{"title":"bad "}`); status != http.StatusBadRequest {
		t.Fatalf("invalid title %d %s", status, body)
	}
	roomCreate(t, rp, ada, "music")
	if status, _, body := call(rp.h, roomsPUT, path, ben, `{"title":"MUSIC"}`); status != http.StatusConflict || string(body) != `{"error":"title_taken"}` {
		t.Fatalf("collision %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsPUT, path, ben, `{"title":"SEMINAR 2"}`); status != http.StatusOK {
		t.Fatalf("own title in another case %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsPUT, "/v1/rooms/"+generalChat, ada, `{"title":"x"}`); status != http.StatusForbidden {
		t.Fatalf("general rename %d %s", status, body)
	}
	direct := callOK(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ada, "")
	var dv roomJSON
	_ = json.Unmarshal([]byte(direct), &dv)
	if status, _, body := call(rp.h, roomsPUT, "/v1/rooms/"+dv.Chat, ada, `{"title":"x"}`); status != http.StatusForbidden {
		t.Fatalf("direct rename %d %s", status, body)
	}

	// A new process still shows the stamp.
	if err := rp.h.rooms.Close(); err != nil {
		t.Fatal(err)
	}
	rp.openRooms(t, channel.Options{})
	if got := roomsSeen(t, rp, ada)[room.Chat]; got.RenamedBy != inst(0x22) || got.Title != "SEMINAR 2" {
		t.Fatalf("after a restart: %+v", got)
	}
}

func TestRenameStampFileIsDamageTolerant(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	room := roomCreate(t, rp, ada, "seminar")
	stamps := filepath.Join(rp.roomsDir, "renames.json")

	if err := os.WriteFile(stamps, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := roomsSeen(t, rp, ada)[room.Chat]; got.RenamedBy != "" {
		t.Fatalf("a damaged file means no stamps: %+v", got)
	}
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat, ada, `{"title":"seminar 2"}`)
	var file map[string]stampJSON
	data, err := os.ReadFile(stamps)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &file); err != nil || file[room.Chat].By != inst(0x11) {
		t.Fatalf("the next rename rewrites the file: %v %s", err, data)
	}

	if err := os.WriteFile(stamps, []byte(strings.Repeat(" ", 1<<20+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := roomsSeen(t, rp, ada)[room.Chat]; got.RenamedBy != "" {
		t.Fatalf("an oversized file means no stamps: %+v", got)
	}

	restore := writeStampsFile
	t.Cleanup(func() { writeStampsFile = restore })
	writeStampsFile = func(string, []byte) error { return fmt.Errorf("disk") }
	// A failed stamp write does not fail the rename (F2): the title changed.
	var renamed roomJSON
	if err := json.Unmarshal([]byte(callOK(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat, ada, `{"title":"seminar 3"}`)), &renamed); err != nil {
		t.Fatal(err)
	}
	if renamed.Title != "seminar 3" || renamed.RenamedBy != "" {
		t.Fatalf("a failed stamp write keeps the rename and carries no stamp: %+v", renamed)
	}
	writeStampsFile = restore
}

func TestStampsForDeletedRoomsAreDropped(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	gone := roomCreate(t, rp, ada, "gone")
	kept := roomCreate(t, rp, ada, "kept")
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+gone.Chat, ada, `{"title":"gone 2"}`)
	if status, _, body := call(rp.h, roomsDEL, "/v1/channels/"+rp.serverID+"/"+gone.Chat+"/membership", ada, ""); status != http.StatusNoContent {
		t.Fatalf("last leaver %d %s", status, body)
	}
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+kept.Chat, ada, `{"title":"kept 2"}`)
	data, err := os.ReadFile(filepath.Join(rp.roomsDir, "renames.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]stampJSON
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if _, ok := file[gone.Chat]; ok || file[kept.Chat].By != inst(0x11) {
		t.Fatalf("stamps after a deletion: %s", data)
	}
}

func TestJoinRoomIsIdempotentAndRefusesDirectAndUnknown(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	room := roomCreate(t, rp, ada, "seminar")
	path := "/v1/rooms/" + room.Chat + "/membership"

	var joined roomJSON
	if err := json.Unmarshal([]byte(callOK(t, rp.h, roomsPUT, path, ben, "")), &joined); err != nil {
		t.Fatal(err)
	}
	if got := memberSet(joined); len(got) != 2 || got[inst(0x22)] != "write" {
		t.Fatalf("joined members %v", got)
	}
	callOK(t, rp.h, roomsPUT, path, ben, "")
	if n := len(memberSet(roomsSeen(t, rp, ada)[room.Chat])); n != 2 {
		t.Fatalf("a second join adds nothing, members %d", n)
	}
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+generalChat+"/membership", ben, "")
	if status, _, body := call(rp.h, roomsPUT, "/v1/rooms/ffffffffffffffff/membership", ben, ""); status != http.StatusNotFound {
		t.Fatalf("unknown room %d %s", status, body)
	}
	callOK(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x11), ben, "")
	direct := directID(inst(0x11), inst(0x22))
	if status, _, body := call(rp.h, roomsPUT, "/v1/rooms/"+direct+"/membership", ben, ""); status != http.StatusNotFound {
		t.Fatalf("direct chat join %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsPUT, "/v1/rooms/bad!/membership", ben, ""); status != http.StatusBadRequest {
		t.Fatalf("malformed chat %d %s", status, body)
	}
}

func TestJoinRoomAtTheMemberLimitIsQuota(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	chen := rp.seat(t, 0x33, "chen")
	room := roomCreate(t, rp, ada, "full")
	var members []channel.Member
	for i := 0; i < 200; i++ {
		members = append(members, channel.Member{Seat: fmt.Sprintf("%032x", i+1), Access: "write"})
	}
	if _, err := rp.h.rooms.SetMembers(rp.serverID, room.Chat, members); err != nil {
		t.Fatal(err)
	}
	if status, _, body := call(rp.h, roomsPUT, "/v1/rooms/"+room.Chat+"/membership", chen, ""); status != http.StatusInsufficientStorage || string(body) != `{"error":"quota"}` {
		t.Fatalf("full room %d %s", status, body)
	}
	// A group with room to spare reaches the store, which can fail. ada is
	// not a member of it, so the join has something to write.
	fresh := roomCreate(t, rp, chen, "fresh")
	restore := setRoomMembers
	t.Cleanup(func() { setRoomMembers = restore })
	setRoomMembers = func(*channel.Store, string, string, []channel.Member) (channel.Info, error) {
		return channel.Info{}, fmt.Errorf("disk")
	}
	expectInternal(t, rp.h, roomsPUT, "/v1/rooms/"+fresh.Chat+"/membership", ada, "")
}

func TestLeaveRoomLastLeaverDeletesIt(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	chen := rp.seat(t, 0x33, "chen")
	room := roomCreate(t, rp, ada, "seminar")
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat+"/membership", ben, "")
	leave := "/v1/channels/" + rp.serverID + "/" + room.Chat + "/membership"
	gen := roomGeneration(t, rp.h, "/v1/channels/"+rp.serverID+"/"+room.Chat, ada)

	if status, _, body := call(rp.h, roomsDEL, leave, chen, ""); status != http.StatusNotFound {
		t.Fatalf("stranger leaves %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsDEL, leave, ben, ""); status != http.StatusNoContent {
		t.Fatalf("member leaves %d %s", status, body)
	}
	if got := memberSet(roomsSeen(t, rp, ada)[room.Chat]); len(got) != 1 {
		t.Fatalf("after one leaves %v", got)
	}
	blobSum := roomBlobID("x")
	callOK(t, rp.h, roomsPUT, "/v1/channels/"+rp.serverID+"/"+room.Chat+"/blobs/"+blobSum, ada, "x")
	if status, _, body := call(rp.h, roomsDEL, leave, ada, ""); status != http.StatusNoContent {
		t.Fatalf("last leaves %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsGET, "/v1/channels/"+rp.serverID+"/"+room.Chat+"/mirror", ada, ""); status != http.StatusNotFound {
		t.Fatalf("deleted room %d %s", status, body)
	}
	if status, _, _ := call(rp.h, roomsPOST, "/v1/channels/"+rp.serverID+"/"+room.Chat+"/comments", ada, `{"generation":"`+gen+`","entries":[]}`); status != http.StatusNotFound {
		t.Fatalf("post to a deleted room %d", status)
	}
	if status, _, _ := call(rp.h, roomsPUT, "/v1/rooms/"+room.Chat+"/membership", chen, ""); status != http.StatusNotFound {
		t.Fatalf("join a deleted room %d", status)
	}
	roomCreate(t, rp, chen, "seminar")
}

func TestDirectChatsOpenForBothSidesAndTheSelf(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	chen := rp.seat(t, 0x33, "chen")
	want := directID(inst(0x11), inst(0x22))

	status, _, body := call(rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ada, "")
	if status != http.StatusCreated {
		t.Fatalf("open %d %s", status, body)
	}
	var v roomJSON
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	if v.Chat != want || v.Kind != kindDirect || len(memberSet(v)) != 2 {
		t.Fatalf("direct view %+v", v)
	}
	if status, _, body := call(rp.h, roomsPUT, "/v1/direct/"+inst(0x11), ben, ""); status != http.StatusOK || !strings.Contains(string(body), want) {
		t.Fatalf("from the other side the chat exists: 200 with the same ID, got %d %s", status, body)
	}
	if status, _, _ := call(rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ada, ""); status != http.StatusOK {
		t.Fatalf("existing direct chat is 200 %d", status)
	}
	self := callOK(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x11), ada, "")
	var sv roomJSON
	_ = json.Unmarshal([]byte(self), &sv)
	if sv.Chat != directID(inst(0x11), inst(0x11)) || len(memberSet(sv)) != 1 {
		t.Fatalf("self chat %+v", sv)
	}
	if status, _, body := call(rp.h, roomsPUT, "/v1/direct/"+inst(0x99), ada, ""); status != http.StatusUnprocessableEntity || string(body) != `{"error":"unknown_member"}` {
		t.Fatalf("unknown seat %d %s", status, body)
	}
	if status, _, _ := call(rp.h, roomsPUT, "/v1/direct/zz", ada, ""); status != http.StatusBadRequest {
		t.Fatalf("malformed seat %d", status)
	}
	if status, _, _ := call(rp.h, roomsPUT, "/v1/direct/"+inst(0x22), "", ""); status != http.StatusUnauthorized {
		t.Fatalf("no token %d", status)
	}

	base := "/v1/channels/" + rp.serverID + "/" + want
	gen := roomGeneration(t, rp.h, base, ada)
	callOK(t, rp.h, roomsPOST, base+"/comments", ben, `{"generation":"`+gen+`","entries":[{"key":"d1","body":{}}]}`)
	if got := callOK(t, rp.h, roomsGET, base+"/comments", ada, ""); !strings.Contains(got, `"d1"`) {
		t.Fatalf("ada reads ben's direct message: %s", got)
	}
	if status, _, body := call(rp.h, roomsGET, base+"/mirror", chen, ""); status != http.StatusNotFound {
		t.Fatalf("stranger %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsDEL, base+"/membership", ada, ""); status != http.StatusForbidden {
		t.Fatalf("direct chat leave %d %s", status, body)
	}
}

func TestRoomPathRules(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	chen := rp.seat(t, 0x33, "chen")
	room := roomCreate(t, rp, ada, "seminar")
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+room.Chat+"/membership", ben, "")
	base := "/v1/channels/" + rp.serverID + "/" + room.Chat
	gen := roomGeneration(t, rp.h, base, ada)
	entries := `{"generation":"` + gen + `","entries":[{"key":"m","body":{}}]}`

	if status, _, body := call(rp.h, roomsPOST, base+"/mirror", ada, entries); status != http.StatusForbidden {
		t.Fatalf("mirror append by a member %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsPUT, base, ada, `{"title":"x"}`); status != http.StatusForbidden {
		t.Fatalf("put channel by a member %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsDEL, base+"?generation="+gen, ben, ""); status != http.StatusForbidden {
		t.Fatalf("delete channel by a member %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsPUT, base+"/members", ben, `{"members":[]}`); status != http.StatusForbidden {
		t.Fatalf("put members by a member %d %s", status, body)
	}
	sum := roomBlobID("x")
	if status, _, body := call(rp.h, roomsPUT, base+"/blobs/"+sum, ben, "x"); status != http.StatusCreated {
		t.Fatalf("blob by a member %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsGET, base+"/blobs/"+sum, ada, ""); status != http.StatusOK {
		t.Fatalf("blob read by a member %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsGET, base+"/blobs/"+sum, chen, ""); status != http.StatusNotFound {
		t.Fatalf("blob by a stranger %d %s", status, body)
	}
	if status, _, body := call(rp.h, roomsPOST, base+"/comments", chen, entries); status != http.StatusNotFound {
		t.Fatalf("comment by a stranger %d %s", status, body)
	}
	callOK(t, rp.h, roomsPOST, base+"/comments", ben, entries)
	if got := callOK(t, rp.h, roomsGET, base+"/comments", ada, ""); !strings.Contains(got, `"m"`) {
		t.Fatalf("member reads %s", got)
	}
}
