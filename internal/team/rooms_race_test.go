package team

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// G1b item 7: 50 goroutines join, leave, post, rename and list rooms at once,
// on one group, a direct chat and general. Run under -race. Afterwards: no room
// without a member (except general), every listed member registered, titles
// unique ignoring case, renames.json parses, and no answer was a 500.
func TestRoomsUnderConcurrentUse(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	var tokens []string
	for i := 0; i < 5; i++ {
		tokens = append(tokens, rp.seat(t, byte(0x11+i), fmt.Sprintf("seat %d", i)))
	}
	group := roomCreate(t, rp, tokens[0], "race room")
	base := "/v1/channels/" + rp.serverID + "/" + group.Chat
	directPath := "/v1/direct/" + inst(0x12)
	if status, _, body := call(rp.h, http.MethodPut, directPath, tokens[0], ""); status != http.StatusCreated {
		t.Fatalf("direct %d %s", status, body)
	}
	direct := directID(inst(0x11), inst(0x12))

	// call is used instead of callOK: a goroutine must not call t.Fatal.
	generation := func(path, token string) string {
		var g struct {
			Generation string `json:"generation"`
		}
		_, _, body := call(rp.h, http.MethodGet, path+"/mirror", token, "")
		_ = json.Unmarshal(body, &g)
		return g.Generation
	}
	statuses := make(chan int, 200)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			token := tokens[i%len(tokens)]
			for step := 0; step < 3; step++ {
				var status int
				switch (i + step) % 6 {
				case 0:
					status, _, _ = call(rp.h, http.MethodPut, base+"/membership", token, "")
				case 1:
					status, _, _ = call(rp.h, http.MethodDelete, base+"/membership", token, "")
				case 2:
					gen := generation("/v1/channels/"+rp.serverID+"/"+generalChat, token)
					status, _, _ = call(rp.h, http.MethodPost, "/v1/channels/"+rp.serverID+"/"+generalChat+"/comments", token,
						`{"generation":"`+gen+`","entries":[{"key":"g`+fmt.Sprint(i, step)+`","body":{}}]}`)
				case 3:
					status, _, _ = call(rp.h, http.MethodPut, "/v1/rooms/"+group.Chat, token, fmt.Sprintf(`{"title":"Race %d"}`, i))
				case 4:
					gen := generation("/v1/channels/"+rp.serverID+"/"+direct, token)
					status, _, _ = call(rp.h, http.MethodPost, "/v1/channels/"+rp.serverID+"/"+direct+"/comments", token,
						`{"generation":"`+gen+`","entries":[{"key":"d`+fmt.Sprint(i, step)+`","body":{}}]}`)
				default:
					status, _, _ = call(rp.h, http.MethodGet, "/v1/rooms", token, "")
				}
				statuses <- status
			}
		}(i)
	}
	wg.Wait()
	close(statuses)
	for status := range statuses {
		if status == http.StatusInternalServerError {
			t.Fatal("a concurrent call answered 500")
		}
	}

	infos, err := rp.h.rooms.List(rp.serverID)
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]string{}
	for _, info := range infos {
		if kindOf(info.Chat) == kindGeneral {
			continue
		}
		if len(info.Members) == 0 {
			t.Errorf("room %s (%q) has no member", info.Chat, info.Title)
		}
		for _, m := range info.Members {
			if _, ok := rp.reg.Seat(m.Seat); !ok {
				t.Errorf("room %s lists an unregistered member %s", info.Chat, m.Seat)
			}
		}
		if info.Title != "" {
			key := strings.ToLower(info.Title)
			if other, dup := titles[key]; dup {
				t.Errorf("title %q is held by %s and %s", info.Title, other, info.Chat)
			}
			titles[key] = info.Chat
		}
	}
	if data, err := os.ReadFile(filepath.Join(rp.roomsDir, "renames.json")); err == nil {
		var stamps map[string]roomStamp
		if err := json.Unmarshal(data, &stamps); err != nil {
			t.Fatalf("renames.json does not parse: %v", err)
		}
	}
}
