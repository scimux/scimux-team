package team

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// F3 (pinning): an ordinary channel a seat owns may use the general chat ID.
// It is not the server's general room: a non-member sees nothing of it, has no
// write, and it is listed without kind. It passes against the current code.
func TestOrdinaryChannelWithTheGeneralIDIsNotGeneral(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	ben := rp.seat(t, 0x22, "ben")
	owner := inst(0x11)
	rp.create(t, ada, owner, generalChat, "not general")
	base := "/v1/channels/" + owner + "/" + generalChat

	if status, _, body := call(rp.h, http.MethodGet, base+"/mirror", ben, ""); status != http.StatusNotFound {
		t.Fatalf("a non-member reads an ordinary channel with the general ID: %d %s", status, body)
	}
	if status, _, body := call(rp.h, http.MethodPost, base+"/comments", ben, `{"generation":"0000000000000000","entries":[]}`); status != http.StatusNotFound {
		t.Fatalf("a non-member writes to it: %d %s", status, body)
	}
	if status, _, body := call(rp.h, http.MethodPut, base+"/blobs/"+roomBlobID("x"), ben, "x"); status != http.StatusNotFound {
		t.Fatalf("a non-member uploads to it: %d %s", status, body)
	}
	if got := callOK(t, rp.h, http.MethodGet, "/v1/channels", ben, ""); strings.Contains(got, `"chat":"`+generalChat+`"`) {
		t.Fatalf("a non-member lists it: %s", got)
	}
	var list struct {
		Channels []map[string]any `json:"channels"`
	}
	if err := json.Unmarshal([]byte(callOK(t, rp.h, http.MethodGet, "/v1/channels?rooms=1", ada, "")), &list); err != nil {
		t.Fatal(err)
	}
	var ordinary, server map[string]any
	for _, c := range list.Channels {
		if c["chat"] != generalChat {
			continue
		}
		if c["owner"] == owner {
			ordinary = c
		} else {
			server = c
		}
	}
	if ordinary == nil || server == nil {
		t.Fatalf("the owner lists its channel and the server lists general: %+v", list.Channels)
	}
	if _, has := ordinary["kind"]; has {
		t.Fatalf("the ordinary channel carries no kind: %+v", ordinary)
	}
	if server["kind"] != kindGeneral {
		t.Fatalf("the server's general carries its kind: %+v", server)
	}
	callOK(t, rp.h, http.MethodGet, base+"/mirror", ada, "")
}
