package team

import (
	"strings"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// G1b item 1: the room limits are flags of the server start, mapped onto the
// rooms store, and a value below 1 is a usage error.

func TestRoomLimitFlagsRefuseValuesBelowOne(t *testing.T) {
	for _, flag := range []string{"-room-log-mib", "-room-blob-mib", "-room-blobs", "-rooms"} {
		for _, bad := range []string{"0", "-1"} {
			_, _, code, err := runCmd("-state-dir", t.TempDir(), flag, bad)
			if code != exitUsage || err == nil || !strings.Contains(err.Error(), flag+" must be at least 1") {
				t.Errorf("%s %s: code %d err %v, want usage error naming the flag", flag, bad, code, err)
			}
		}
		if _, _, code, err := runCmd("-state-dir", t.TempDir(), flag, "many"); code != exitUsage || err == nil {
			t.Errorf("%s many: code %d err %v, want usage error", flag, code, err)
		}
	}
}

func TestRoomLimitFlagsStartTheServer(t *testing.T) {
	r := startServer(t, t.TempDir(), "127.0.0.1:0", "-room-log-mib", "1", "-room-blob-mib", "1", "-room-blobs", "1", "-rooms", "1")
	r.finish()
}

func TestRoomLimitFlagsReachTheRoomsStore(t *testing.T) {
	saveTeamSeams(t)
	open := openRoomStore
	t.Cleanup(func() { openRoomStore = open })
	var got channel.Options
	openRoomStore = func(dir string, opts channel.Options) (*channel.Store, error) {
		got = opts
		return open(dir, opts)
	}
	r := startServer(t, t.TempDir(), "127.0.0.1:0", "-room-log-mib", "2", "-room-blob-mib", "3", "-room-blobs", "4", "-rooms", "5")
	r.finish()
	if got.MaxLogBytes != 2<<20 || got.MaxBlobBytes != 3<<20 || got.MaxBlobsPerChannel != 4 || got.MaxChannelsPerOwner != 5 {
		t.Fatalf("store options from flags: %+v", got)
	}
}

func TestRoomLimitDefaultsAndMapping(t *testing.T) {
	if got := defaultRoomLimits(); got != (roomLimits{logMiB: 1024, blobMiB: 4096, blobs: 65536, rooms: 4096}) {
		t.Fatalf("defaults %+v", got)
	}
	o := roomStoreOptions(roomLimits{logMiB: 1, blobMiB: 4096, blobs: 65536, rooms: 4096})
	if o.MaxLogBytes != 1<<20 || o.MaxBlobBytes != 4096<<20 || o.MaxBlobsPerChannel != 65536 || o.MaxChannelsPerOwner != 4096 {
		t.Fatalf("mapping %+v", o)
	}
	if err := (roomLimits{logMiB: 1, blobMiB: 1, blobs: 1, rooms: 1}).validate(); err != nil {
		t.Fatalf("all at one is valid: %v", err)
	}
}
