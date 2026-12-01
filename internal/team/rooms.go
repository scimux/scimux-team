package team

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/scimux/scimux-team/internal/channel"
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

// Seams for the S2 red commit. Tests replace them to force a failure a
// healthy store will not produce.
var (
	putRoomTitle = func(st *channel.Store, owner, chat, title string) (channel.Info, error) {
		return channel.Info{}, nil
	}
	setRoomMembers = func(st *channel.Store, owner, chat string, members []channel.Member) (channel.Info, error) {
		return channel.Info{}, nil
	}
	writeStampsFile = func(dir string, data []byte) error { return nil }
)
