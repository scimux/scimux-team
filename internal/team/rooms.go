package team

import (
	"io"

	"github.com/scimux/scimux-team/internal/channel"
)

// Stubs for the red commit of slice S1. The real code replaces them.

const generalChat = "0000000000000000"

const (
	kindGeneral = "general"
	kindGroup   = "group"
	kindDirect  = "direct"
)

func kindOf(chat string) string { return "" }

func directID(a, b string) string { return "" }

func newGroupID(r io.Reader) (string, error) { return "", nil }

func validRoomTitle(title string) bool { return false }

func ensureGeneral(st *channel.Store, serverID string) error { return nil }

func (s *server) storeFor(owner string) *channel.Store { return s.channels }
