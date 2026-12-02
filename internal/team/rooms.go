package team

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/scimux/scimux-team/internal/channel"
	"github.com/scimux/scimux-team/internal/registry"
)

// Rooms are server-owned channels (plan §2.1, decisions D-a to D-k). A room
// is a channel whose owner is the server ID, so the comments and blob
// engines serve it unchanged. Its kind is encoded in its chat ID.

// generalChat is the one general room. No seat can leave it or rename it.
const generalChat = "0000000000000000"

const (
	kindGeneral = "general"
	kindGroup   = "group"
	kindDirect  = "direct"
)

// maxRoomTitleBytes is the longest group title, in bytes of UTF-8.
const maxRoomTitleBytes = 80

// maxRoomMembers is the most seats one group holds.
const maxRoomMembers = 200

// stampsName is the rename stamp file under the rooms directory (D-d).
const stampsName = "renames.json"

// maxStampsBytes bounds the stamp file. A larger file is damage.
const maxStampsBytes = 1 << 20

// errTitleTaken is a group title that another room of the server has,
// ignoring case. It answers 409 title_taken.
var errTitleTaken = errors.New("title taken")

// Seams. Tests replace them to force a failure a healthy store will not
// produce.
var (
	putRoomTitle = func(st *channel.Store, owner, chat, title string) (channel.Info, error) {
		info, _, err := st.Put(owner, chat, title)
		return info, err
	}
	setRoomMembers = func(st *channel.Store, owner, chat string, members []channel.Member) (channel.Info, error) {
		return st.SetMembers(owner, chat, members)
	}
	writeStampsFile = writeStamps
)

// kindOf reports the kind a chat ID encodes. A direct chat is "d" followed by
// 15 hex digits; a group ID never starts with "d" (D-b).
func kindOf(chat string) string {
	if chat == generalChat {
		return kindGeneral
	}
	if len(chat) == 16 && chat[0] == 'd' {
		return kindDirect
	}
	return kindGroup
}

// directID is the chat ID of the direct chat between seats a and b, in either
// order. A chat with yourself has a == b.
func directID(a, b string) string {
	lo, hi := a, b
	if hi < lo {
		lo, hi = hi, lo
	}
	sum := sha256.Sum256([]byte(lo + hi))
	return "d" + hex.EncodeToString(sum[:])[:15]
}

// newGroupID draws 16 random hex digits for a group. A draw that starts with
// "d" or is all zeros is discarded, so the kind is always group. A nil source
// is crypto/rand.
func newGroupID(r io.Reader) (string, error) {
	if r == nil {
		r = rand.Reader
	}
	for {
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return "", err
		}
		id := hex.EncodeToString(b[:])
		if id[0] != 'd' && id != generalChat {
			return id, nil
		}
	}
}

// newFreeGroupID draws group IDs until one is not the chat ID of a room the
// server has. A room that cannot be read at that ID is an error, not a free ID.
func newFreeGroupID(rs *channel.Store, serverID string, r io.Reader) (string, error) {
	for {
		id, err := newGroupID(r)
		if err != nil {
			return "", err
		}
		_, err = rs.Meta(serverID, id)
		if errors.Is(err, channel.ErrNotFound) {
			return id, nil
		}
		if err != nil {
			return "", err
		}
	}
}

// validRoomTitle applies the group title rule: 1 to 80 bytes of UTF-8, no
// control character, no leading or trailing space.
func validRoomTitle(title string) bool {
	if len(title) == 0 || len(title) > maxRoomTitleBytes || !utf8.ValidString(title) {
		return false
	}
	if strings.TrimSpace(title) != title {
		return false
	}
	for _, r := range title {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// ensureGeneral creates the general room when the store does not have it.
// It runs at start-up, before the listener binds.
func ensureGeneral(st *channel.Store, serverID string) error {
	_, err := st.Get(serverID, generalChat)
	if !errors.Is(err, channel.ErrNotFound) {
		return err
	}
	_, _, err = st.Put(serverID, generalChat, "general")
	return err
}

// storeFor returns the store that holds owner's channels: the rooms store
// when the owner is the server itself, the channel store otherwise.
func (s *server) storeFor(owner string) *channel.Store {
	if owner == s.reg.Server().ID {
		return s.rooms
	}
	return s.channels
}

// effectiveAccess is accessOf with one room rule: every registered seat may
// write to general, whose stored member list is empty (D-c).
func effectiveAccess(serverID, seat string, info channel.Info) int {
	acc := accessOf(seat, info)
	if acc == accessNone && info.Owner == serverID && info.Chat == generalChat {
		return needWrite
	}
	return acc
}

// authedSeat is the authentication step every room route runs before it
// reads a body or a store.
func authedSeat(reg *registry.Registry, r *http.Request) (registry.Seat, error) {
	seat, ok := authenticate(reg, r)
	if !ok {
		return registry.Seat{}, errUnauthorized
	}
	return seat, nil
}

// seatCount is the number of registered seats. The server ID is never a seat
// (F1), so an older registry that holds one does not count it.
func (s *server) seatCount() int {
	n := 0
	for _, seat := range s.reg.Seats() {
		if seat.ID != s.reg.Server().ID {
			n++
		}
	}
	return n
}

// roomStore returns the rooms store and the server ID that owns it.
func (s *server) roomStore() (*channel.Store, string, error) {
	if s.rooms == nil {
		return nil, "", errNoChannels
	}
	return s.rooms, s.reg.Server().ID, nil
}

// checkRoomTitle refuses a title that a room other than self already has,
// ignoring case. Direct chats have no title, so they never match.
func checkRoomTitle(rs *channel.Store, serverID, title, self string) error {
	infos, err := rs.List(serverID)
	if err != nil {
		return err
	}
	for _, info := range infos {
		if info.Chat != self && strings.EqualFold(info.Title, title) {
			return errTitleTaken
		}
	}
	return nil
}

// createRoomChat makes a room with its members. A room whose members cannot
// be written is removed, so a failed create leaves no room behind.
func createRoomChat(rs *channel.Store, serverID, chat, title string, members []channel.Member) (channel.Info, error) {
	info, err := putRoomTitle(rs, serverID, chat, title)
	if err != nil {
		return channel.Info{}, err
	}
	info, err = setRoomMembers(rs, serverID, chat, members)
	if err != nil {
		_ = rs.Delete(serverID, chat)
		return channel.Info{}, err
	}
	return info, nil
}

// roomViewOf is the channel object of a room (D-g). The members are shown to
// every caller who can see the room; general has none stored.
func roomViewOf(info channel.Info, caller string, stamps map[string]roomStamp) channelView {
	kind := kindOf(info.Chat)
	v := channelViewOf(info, accessName(effectiveAccess(info.Owner, caller, info)))
	v.Kind = kind
	if kind != kindGeneral {
		members := append([]channel.Member{}, info.Members...)
		v.Members = &members
	}
	if st, ok := stamps[info.Chat]; ok {
		v.RenamedBy, v.RenamedAt = st.By, st.At
	}
	return v
}

// roomStamp records who renamed a group and when.
type roomStamp struct {
	By string `json:"by"`
	At string `json:"at"`
}

// loadStamps reads renames.json. A missing, oversized or damaged file means
// no stamps; the next rename rewrites it.
func loadStamps(dir string) map[string]roomStamp {
	path := filepath.Join(dir, stampsName)
	info, err := os.Stat(path)
	if err != nil || info.Size() > maxStampsBytes {
		return map[string]roomStamp{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]roomStamp{}
	}
	var out map[string]roomStamp
	if err := json.Unmarshal(data, &out); err != nil || out == nil {
		return map[string]roomStamp{}
	}
	return out
}

// writeStamps replaces renames.json with data, through a temporary file.
func writeStamps(dir string, data []byte) error {
	path := filepath.Join(dir, stampsName)
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// saveRename stamps chat as renamed by seat and drops stamps of rooms that no
// longer exist. It returns the stamps it wrote.
func (s *server) saveRename(rs *channel.Store, serverID, chat, seat string) (map[string]roomStamp, error) {
	keep := map[string]roomStamp{}
	for key, st := range loadStamps(s.roomsDir) {
		if _, err := rs.Meta(serverID, key); err == nil {
			keep[key] = st
		}
	}
	keep[chat] = roomStamp{By: seat, At: formatStamp(nowFn())}
	data, err := json.Marshal(keep)
	// coverage-exempt: a map of plain strings cannot fail to encode
	if err != nil {
		// coverage-exempt: a map of plain strings cannot fail to encode
		return nil, err
	}
	if err := writeStampsFile(s.roomsDir, data); err != nil {
		return nil, err
	}
	return keep, nil
}

// roomViews is the rooms the seat may see, for GET /v1/channels?rooms=1.
// The store lists them ordered by chat, and general sorts first.
func (s *server) roomViews(seat string) ([]channelView, error) {
	rs, serverID, err := s.roomStore()
	if err != nil {
		return nil, err
	}
	infos, err := rs.List(serverID)
	if err != nil {
		return nil, err
	}
	stamps := loadStamps(s.roomsDir)
	out := []channelView{}
	for _, info := range infos {
		if effectiveAccess(serverID, seat, info) != accessNone {
			v, err := s.roomView(info, seat, stamps)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
	}
	return out, nil
}

// wantRooms reports whether the query asks for rooms: exactly rooms=1.
func wantRooms(r *http.Request) bool {
	vals := r.URL.Query()["rooms"]
	return len(vals) == 1 && vals[0] == "1"
}

// leaveRoom removes the caller from a group. The last member deletes the
// group, with its logs and blobs. General and direct chats cannot be left.
func (s *server) leaveRoom(g gateResult, chat string) error {
	if kindOf(chat) != kindGroup {
		return errForbidden
	}
	serverID := s.reg.Server().ID
	if len(g.info.Members) <= 1 {
		return s.rooms.Delete(serverID, chat)
	}
	return s.rooms.RemoveMember(serverID, chat, g.seat.ID)
}

type roomEntry struct {
	Chat        string     `json:"chat"`
	Title       string     `json:"title"`
	Kind        string     `json:"kind"`
	CreatedAt   string     `json:"created_at"`
	MemberCount int        `json:"member_count"`
	Joined      bool       `json:"joined"`
	Usage       *usageJSON `json:"usage,omitempty"`
}

type roomsResp struct {
	Rooms        []roomEntry `json:"rooms"`
	CapableSeats []string    `json:"capable_seats"`
}

// noteCapable remembers that seat asked for rooms (G1b item 4). The caller
// holds the handler mutex.
func (s *server) noteCapable(seat string) {
	if s.capable == nil {
		s.capable = map[string]bool{}
	}
	if s.capable[seat] {
		return
	}
	s.capable[seat] = true
	if s.roomsDir != "" {
		// A failed write keeps the seat in memory and does not fail the answer.
		_ = writeCapable(s.roomsDir, s.capable)
	}
}

// capableSeats lists the remembered seats that are still registered, sorted.
func (s *server) capableSeats() []string {
	out := []string{}
	for seat := range s.capable {
		if _, ok := s.reg.Seat(seat); ok {
			out = append(out, seat)
		}
	}
	sort.Strings(out)
	return out
}

// roomFunc is the body of a room route. It runs under the handler mutex, after
// the caller is authenticated and the rooms store is found.
type roomFunc func(seat registry.Seat, rs *channel.Store, serverID string) error

// roomPreamble is what every room route does first: authenticate the caller,
// find the rooms store, then run fn. The caller holds the handler mutex.
func (s *server) roomPreamble(r *http.Request, fn roomFunc) error {
	seat, err := authedSeat(s.reg, r)
	if err != nil {
		return err
	}
	rs, serverID, err := s.roomStore()
	if err != nil {
		return err
	}
	return fn(seat, rs, serverID)
}

// roomCall runs fn under the handler mutex with the room preamble.
func (s *server) roomCall(r *http.Request, fn roomFunc) error {
	return s.withRegistry(func() error { return s.roomPreamble(r, fn) })
}

// authOnly runs authentication before a body is read.
func (s *server) authOnly(w http.ResponseWriter, r *http.Request) bool {
	err := s.withRegistry(func() error {
		_, err := authedSeat(s.reg, r)
		return err
	})
	if err != nil {
		s.finish(w, err, 0, nil)
		return false
	}
	return true
}

// roomCheck runs visibility and permission for a group that the caller may
// rename. It answers before any body is read.
func (s *server) roomCheck(w http.ResponseWriter, r *http.Request, chat string) bool {
	err := s.roomCall(r, func(_ registry.Seat, _ *channel.Store, serverID string) error {
		if _, err := s.gate(r, serverID, chat, needRead, false); err != nil {
			return err
		}
		if kindOf(chat) != kindGroup {
			return errForbidden
		}
		return nil
	})
	if err != nil {
		s.finish(w, err, 0, nil)
		return false
	}
	return true
}

// listRooms answers GET /v1/rooms: general first, then groups by title, then
// chat. Direct chats are never listed.
func (s *server) listRooms(w http.ResponseWriter, r *http.Request) {
	var resp roomsResp
	err := s.withRegistry(func() error {
		// GET patterns also match HEAD. This server does not list HEAD.
		if r.Method != http.MethodGet {
			return errNotFound
		}
		return s.roomPreamble(r, func(seat registry.Seat, rs *channel.Store, serverID string) error {
			infos, err := rs.List(serverID)
			if err != nil {
				return err
			}
			seats := s.seatCount()
			out := []roomEntry{}
			for _, info := range infos {
				kind := kindOf(info.Chat)
				if kind == kindDirect {
					continue
				}
				count := len(info.Members)
				if kind == kindGeneral {
					count = seats
				}
				joined := effectiveAccess(serverID, seat.ID, info) != accessNone
				entry := roomEntry{
					Chat:        info.Chat,
					Title:       info.Title,
					Kind:        kind,
					CreatedAt:   formatStamp(info.Created),
					MemberCount: count,
					Joined:      joined,
				}
				if joined {
					u, err := roomUsageOf(rs, serverID, info.Chat)
					if err != nil {
						return err
					}
					entry.Usage = usageOf(u)
				}
				out = append(out, entry)
			}
			sort.Slice(out, func(i, j int) bool {
				gi, gj := out[i].Kind == kindGeneral, out[j].Kind == kindGeneral
				if gi != gj {
					return gi
				}
				li, lj := strings.ToLower(out[i].Title), strings.ToLower(out[j].Title)
				return li < lj || (li == lj && out[i].Chat < out[j].Chat)
			})
			resp = roomsResp{Rooms: out, CapableSeats: s.capableSeats()}
			return nil
		})
	})
	s.finish(w, err, http.StatusOK, resp)
}

// createRoom answers POST /v1/rooms with a new group whose only member is the
// caller.
func (s *server) createRoom(w http.ResponseWriter, r *http.Request) {
	if !s.authOnly(w, r) {
		return
	}
	var req titleReq
	if !readJSON(w, r, &req) {
		return
	}
	var view channelView
	err := s.roomCall(r, func(seat registry.Seat, rs *channel.Store, serverID string) error {
		if !validRoomTitle(req.Title) {
			return channel.ErrInvalid
		}
		if err := checkRoomTitle(rs, serverID, req.Title, ""); err != nil {
			return err
		}
		id, err := newFreeGroupID(rs, serverID, s.entropy)
		if err != nil {
			return err
		}
		info, err := createRoomChat(rs, serverID, id, req.Title, []channel.Member{{Seat: seat.ID, Access: "write"}})
		if err != nil {
			return err
		}
		view, err = s.roomView(info, seat.ID, loadStamps(s.roomsDir))
		return err
	})
	s.finish(w, err, http.StatusCreated, view)
}

// renameRoom answers PUT /v1/rooms/{chat}. Only members of a group may rename
// it; the rename is stamped with the caller and the time.
func (s *server) renameRoom(w http.ResponseWriter, r *http.Request) {
	chat := r.PathValue("chat")
	if !s.roomCheck(w, r, chat) {
		return
	}
	var req titleReq
	if !readJSON(w, r, &req) {
		return
	}
	var view channelView
	err := s.roomCall(r, func(_ registry.Seat, rs *channel.Store, serverID string) error {
		// roomCheck already ran the store, visibility and kind checks for this
		// request. The gate runs again, because the seat may be revoked while
		// the body is read.
		g, err := s.gate(r, serverID, chat, needRead, false)
		if err != nil {
			return err
		}
		if !validRoomTitle(req.Title) {
			return channel.ErrInvalid
		}
		if err := checkRoomTitle(rs, serverID, req.Title, chat); err != nil {
			return err
		}
		info, err := putRoomTitle(rs, serverID, chat, req.Title)
		if err != nil {
			return err
		}
		// The title has changed, so a failed stamp write does not fail the
		// rename (D-d, F2). Without a stamp the view carries no renamed_by.
		stamps, _ := s.saveRename(rs, serverID, chat, g.seat.ID)
		view, err = s.roomView(info, g.seat.ID, stamps)
		return err
	})
	s.finish(w, err, http.StatusOK, view)
}

// joinRoom answers PUT /v1/rooms/{chat}/membership. Joining is idempotent,
// and general is always answered without a change.
func (s *server) joinRoom(w http.ResponseWriter, r *http.Request) {
	chat := r.PathValue("chat")
	var view channelView
	err := s.roomCall(r, func(seat registry.Seat, rs *channel.Store, serverID string) error {
		if !validChatID(chat) {
			return channel.ErrInvalid
		}
		info, err := rs.Get(serverID, chat)
		if errors.Is(err, channel.ErrNotFound) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if kindOf(chat) == kindDirect {
			return errNotFound
		}
		if effectiveAccess(serverID, seat.ID, info) == accessNone {
			members := append(append([]channel.Member{}, info.Members...), channel.Member{Seat: seat.ID, Access: "write"})
			if len(members) > maxRoomMembers {
				return channel.ErrQuota
			}
			if info, err = setRoomMembers(rs, serverID, chat, members); err != nil {
				return err
			}
		}
		view, err = s.roomView(info, seat.ID, loadStamps(s.roomsDir))
		return err
	})
	s.finish(w, err, http.StatusOK, view)
}

// openDirect answers PUT /v1/direct/{seat} with the direct chat between the
// caller and that seat. It is 201 when it is created and 200 when it exists.
func (s *server) openDirect(w http.ResponseWriter, r *http.Request) {
	other := r.PathValue("seat")
	var view channelView
	status := http.StatusOK
	err := s.roomCall(r, func(seat registry.Seat, rs *channel.Store, serverID string) error {
		if !validID(other) {
			return channel.ErrInvalid
		}
		peer, ok := s.reg.Seat(other)
		if !ok {
			return errUnknownMember
		}
		id := directID(seat.ID, peer.ID)
		info, err := rs.Get(serverID, id)
		if errors.Is(err, channel.ErrNotFound) {
			members := []channel.Member{{Seat: seat.ID, Access: "write"}, {Seat: peer.ID, Access: "write"}}
			if peer.ID == seat.ID {
				members = members[:1]
			}
			if info, err = createRoomChat(rs, serverID, id, "", members); err != nil {
				return err
			}
			status = http.StatusCreated
		} else if err != nil {
			return err
		}
		view, err = s.roomView(info, seat.ID, loadStamps(s.roomsDir))
		return err
	})
	s.finish(w, err, status, view)
}

// sweepRooms is the rooms' share of reconcile (D-j). A direct chat with an
// inactive seat is deleted, and so is a group with no active member. Then
// reconcile strips the inactive members of the groups that remain. general is
// never deleted. A failed removal is returned, so the sweep stays due.
func sweepRooms(st *channel.Store, serverID string, active func(string) bool) error {
	infos, err := st.List(serverID)
	if err != nil {
		return err
	}
	for _, info := range infos {
		kind := kindOf(info.Chat)
		if kind == kindGeneral {
			continue
		}
		live := 0
		for _, m := range info.Members {
			if active(m.Seat) {
				live++
			}
		}
		if (kind == kindDirect && live < len(info.Members)) || (kind == kindGroup && live == 0) {
			// coverage-exempt: the removal of a chat directory fails only on a syscall error
			if err := st.Delete(serverID, info.Chat); err != nil {
				// coverage-exempt: the removal of a chat directory fails only on a syscall error
				return err
			}
		}
	}
	return reconcileStore(st, func(id string) bool {
		return id == serverID || active(id)
	})
}

// ensureGeneralRoom is the start-up call that creates general. A test replaces
// it to stop the server at start-up.
var ensureGeneralRoom = ensureGeneral

// roomLimits are the -room-* flags of the server start (G1b item 1).
type roomLimits struct {
	logMiB, blobMiB, blobs, rooms int
}

// defaultRoomLimits are the flag defaults (plan §2.2).
func defaultRoomLimits() roomLimits {
	return roomLimits{logMiB: 1024, blobMiB: 4096, blobs: 65536, rooms: 4096}
}

// validate refuses a limit below 1. The message names the flag.
func (l roomLimits) validate() error {
	checks := []struct {
		name string
		v    int
	}{{"-room-log-mib", l.logMiB}, {"-room-blob-mib", l.blobMiB}, {"-room-blobs", l.blobs}, {"-rooms", l.rooms}}
	for _, c := range checks {
		if c.v < 1 {
			return fmt.Errorf("%s must be at least 1", c.name)
		}
	}
	return nil
}

// roomStoreOptions maps the flags onto the rooms store. The store's other
// options keep their defaults; the clock is set by the caller.
func roomStoreOptions(l roomLimits) channel.Options {
	return channel.Options{
		MaxLogBytes:         int64(l.logMiB) << 20,
		MaxBlobBytes:        int64(l.blobMiB) << 20,
		MaxBlobsPerChannel:  l.blobs,
		MaxChannelsPerOwner: l.rooms,
	}
}

// usageJSON is the usage object of a room (G1b item 2). Stub for the red commit.
type usageJSON struct {
	LogBytes  int64 `json:"log_bytes"`
	LogMax    int64 `json:"log_max"`
	BlobBytes int64 `json:"blob_bytes"`
	BlobMax   int64 `json:"blob_max"`
	Blobs     int   `json:"blobs"`
	BlobsMax  int   `json:"blobs_max"`
}

// roomUsageOf reads a room's usage. A test replaces it to fail the read.
var roomUsageOf = func(st *channel.Store, owner, chat string) (channel.Usage, error) {
	return st.Usage(owner, chat)
}

// usageOf is the wire form of a room's usage.
func usageOf(u channel.Usage) *usageJSON {
	return &usageJSON{LogBytes: u.LogBytes, LogMax: u.LogMax, BlobBytes: u.BlobBytes, BlobMax: u.BlobMax, Blobs: u.Blobs, BlobsMax: u.BlobsMax}
}

// roomView is the channel object of a room with its usage (G1b item 2).
func (s *server) roomView(info channel.Info, caller string, stamps map[string]roomStamp) (channelView, error) {
	u, err := roomUsageOf(s.rooms, info.Owner, info.Chat)
	if err != nil {
		return channelView{}, err
	}
	v := roomViewOf(info, caller, stamps)
	v.Usage = usageOf(u)
	return v, nil
}

// roomCounts are the rooms of a state directory, by kind (G1b item 3).
type roomCounts struct {
	General int `json:"general"`
	Groups  int `json:"groups"`
	Direct  int `json:"direct"`
}

// roomsSummary counts the rooms under <state>/rooms and the bytes of their
// logs and blobs. The scan is the channel store's (ScanChats): read-only, so it
// is safe while a server holds the same state directory. Team keeps only the
// kind counting.
func roomsSummary(stateDir string) (roomCounts, int64, error) {
	var counts roomCounts
	chats, err := channel.ScanChats(filepath.Join(stateDir, "rooms", "channels"))
	if err != nil {
		return counts, 0, err
	}
	var total int64
	for _, c := range chats {
		total += c.Bytes
		switch kindOf(c.Chat) {
		case kindGeneral:
			counts.General++
		case kindGroup:
			counts.Groups++
		case kindDirect:
			counts.Direct++
		}
	}
	return counts, total, nil
}

// capableName is the file of seats that asked for rooms (D2). It is written only
// when a seat is first seen, and pruned on the sweep.
const capableName = "capable.json"

// maxCapableBytes bounds capable.json. A larger file is damage.
const maxCapableBytes = 1 << 16

// loadCapable reads capable.json. A missing, oversized, unreadable or damaged file
// means no seats; the next change rewrites it.
func loadCapable(dir string) map[string]bool {
	out := map[string]bool{}
	path := filepath.Join(dir, capableName)
	info, err := os.Stat(path)
	if err != nil || info.Size() > maxCapableBytes {
		return out
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var seats []string
	if err := json.Unmarshal(data, &seats); err != nil {
		return out
	}
	for _, seat := range seats {
		out[seat] = true
	}
	return out
}

// writeCapable replaces capable.json with the sorted seats, through a temporary
// file, as renames.json is written.
func writeCapable(dir string, seats map[string]bool) error {
	list := make([]string, 0, len(seats))
	for seat := range seats {
		list = append(list, seat)
	}
	sort.Strings(list)
	data, err := json.Marshal(list)
	// coverage-exempt: a slice of plain strings cannot fail to encode
	if err != nil {
		// coverage-exempt: a slice of plain strings cannot fail to encode
		return err
	}
	path := filepath.Join(dir, capableName)
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return err
	}
	// coverage-exempt: the rename fails only on a syscall error
	if err := os.Rename(path+".tmp", path); err != nil {
		// coverage-exempt: the rename fails only on a syscall error
		return err
	}
	return nil
}

// restoreCapable loads the capable seats from the rooms directory at start and
// drops the ones that are no longer registered.
func (s *server) restoreCapable(active func(string) bool) {
	s.capable = loadCapable(s.roomsDir)
	s.pruneCapable(active)
}

// pruneCapable drops the seats that are no longer registered, on the sweep. The
// file is rewritten only when the set changes.
func (s *server) pruneCapable(active func(string) bool) {
	changed := false
	for seat := range s.capable {
		if !active(seat) {
			delete(s.capable, seat)
			changed = true
		}
	}
	if changed && s.roomsDir != "" {
		// A failed write is retried at the next change; the memory is right now.
		_ = writeCapable(s.roomsDir, s.capable)
	}
}
