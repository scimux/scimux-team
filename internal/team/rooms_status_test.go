package team

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// G1b item 3: status counts the rooms and their bytes (logs and blobs). It
// reads the directory and changes nothing, so it works while the server runs.

// treeHash is a digest of every file under dir: its path and bytes.
func treeHash(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		h.Write([]byte(path))
		h.Write(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// roomFileBytes sums the mirror, comments and blob files of the channels that
// have a channel.json; a leftover directory without one is not a room.
func roomFileBytes(t *testing.T, roomsDir string) int64 {
	t.Helper()
	var total int64
	err := filepath.WalkDir(filepath.Join(roomsDir, "channels"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		chatDir := filepath.Dir(path)
		if strings.HasSuffix(filepath.Base(chatDir), "blobs") {
			chatDir = filepath.Dir(chatDir)
		}
		if _, err := os.Stat(filepath.Join(chatDir, "channel.json")); err != nil {
			return nil
		}
		name := filepath.Base(path)
		if name == "mirror.jsonl" || name == "comments.jsonl" || strings.HasSuffix(filepath.Dir(path), "blobs") {
			info, err := d.Info()
			if err != nil {
				return err
			}
			total += info.Size()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return total
}

func TestStatusCountsRoomsWhileTheServerRuns(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	chen := rp.seat(t, 0x33, "chen")
	seminar := roomCreate(t, rp, ada, "seminar")
	callOK(t, rp.h, roomsPUT, "/v1/rooms/"+seminar.Chat+"/membership", ben, "")
	roomCreate(t, rp, chen, "music")
	callOK(t, rp.h, roomsPUT, "/v1/direct/"+inst(0x22), ada, "")
	base := "/v1/channels/" + rp.serverID + "/" + seminar.Chat
	callOK(t, rp.h, roomsPUT, base+"/blobs/"+roomBlobID("hello"), ada, "hello")
	// A leftover directory without channel.json and a stray file are not rooms.
	leftover := filepath.Join(rp.roomsDir, "channels", rp.serverID, "leftover")
	if err := os.MkdirAll(leftover, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(leftover, "comments.jsonl"), make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rp.roomsDir, "channels", rp.serverID, "stray"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	before := treeHash(t, rp.roomsDir)
	stdout, stderr, code, err := runCmd("-state-dir", rp.dir, "-json", "status")
	if err != nil || code != exitOK || stderr != "" {
		t.Fatalf("status while running %d %v %s", code, err, stderr)
	}
	var got struct {
		Rooms struct {
			General int `json:"general"`
			Groups  int `json:"groups"`
			Direct  int `json:"direct"`
		} `json:"rooms"`
		RoomBytes int64 `json:"room_bytes"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got.Rooms.General != 1 || got.Rooms.Groups != 2 || got.Rooms.Direct != 1 {
		t.Fatalf("room counts %+v", got.Rooms)
	}
	if want := roomFileBytes(t, rp.roomsDir); got.RoomBytes != want || want == 0 {
		t.Fatalf("room bytes %d, want %d", got.RoomBytes, want)
	}
	if after := treeHash(t, rp.roomsDir); after != before {
		t.Fatal("status changed the rooms directory")
	}

	stdout, _, code, err = runCmd("-state-dir", rp.dir, "status")
	if err != nil || code != exitOK || !strings.Contains(stdout, "rooms: general 1, groups 2, direct 1\nroom bytes: ") {
		t.Fatalf("human status %d %v %q", code, err, stdout)
	}
	// The running server still takes writes after status.
	callOK(t, rp.h, roomsPUT, base+"/blobs/"+roomBlobID("world"), ada, "world")
}

func TestStatusOfAStateWithoutRoomsIsZero(t *testing.T) {
	dir := t.TempDir()
	if _, err := os.Stat(filepath.Join(dir, "rooms")); !os.IsNotExist(err) {
		t.Fatal("fixture has a rooms directory")
	}
	stdout, _, code, err := runCmd("-state-dir", dir, "-json", "status")
	if err != nil || code != exitOK || !strings.Contains(stdout, `"rooms":{"general":0,"groups":0,"direct":0},"room_bytes":0`) {
		t.Fatalf("no rooms directory %d %v %s", code, err, stdout)
	}
}

// status ignores what is not a room and refuses what it cannot count.
func TestStatusIgnoresStraysAndRefusesDamage(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	room := roomCreate(t, rp, ada, "seminar")
	base := "/v1/channels/" + rp.serverID + "/" + room.Chat
	callOK(t, rp.h, roomsPUT, base+"/blobs/"+roomBlobID("hello"), ada, "hello")
	if err := os.WriteFile(filepath.Join(rp.roomsDir, "channels", "stray.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(rp.roomsDir, "channels", rp.serverID, room.Chat, "blobs", "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, code, err := runCmd("-state-dir", rp.dir, "-json", "status"); err != nil || code != exitOK {
		t.Fatalf("a stray file and a blob subdirectory are ignored: %d %v", code, err)
	}

	logPath := filepath.Join(rp.roomsDir, "channels", rp.serverID, room.Chat, "mirror.jsonl")
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := runCmd("-state-dir", rp.dir, "status"); err == nil {
		t.Fatal("a room with a missing log is damage")
	}
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	blobs := filepath.Join(rp.roomsDir, "channels", rp.serverID, room.Chat, "blobs")
	if err := os.RemoveAll(blobs); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blobs, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := runCmd("-state-dir", rp.dir, "status"); err == nil {
		t.Fatal("a blobs path that is a file is damage")
	}
}

// A rooms path that is a file cannot be read as a directory.
func TestStatusRefusesARoomsPathThatIsAFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rooms"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := runCmd("-state-dir", dir, "status"); err == nil {
		t.Fatal("a rooms path that is a file is an error")
	}
}
