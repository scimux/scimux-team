package team

import (
	"net/http"
	"strings"
	"testing"

	"github.com/scimux/scimux-team/internal/channel"
)

// F1: the server ID is public (hello answers it), so no seat may use it as its
// installation ID, and no seat that has it is ever authenticated.

func TestRegisterRefusesTheServerIDAsInstallation(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	code, _, err := rp.reg.Issue()
	if err != nil {
		t.Fatal(err)
	}
	status, _, body := call(rp.h, http.MethodPost, "/v1/register", "", jsonBody(code, rp.serverID, "rogue"))
	if status != http.StatusBadRequest || string(body) != `{"error":"bad_request"}` {
		t.Fatalf("register with the server ID %d %s, want 400 bad_request", status, body)
	}
	// The refusal does not spend the join code.
	if status, _, body := call(rp.h, http.MethodPost, "/v1/register", "", jsonBody(code, inst(0x44), "dana")); status != http.StatusCreated {
		t.Fatalf("the code is still unused %d %s", status, body)
	}
}

func TestSeatWithTheServerIDIsNeverAuthenticated(t *testing.T) {
	rp := newRoomParty(t, channel.Options{})
	ada := rp.seat(t, 0x11, "ada")
	code, _, err := rp.reg.Issue()
	if err != nil {
		t.Fatal(err)
	}
	// Seeded through the registry, as a registry written by an older binary would hold it.
	rogue, _, err := rp.reg.Register(code, rp.serverID, "rogue")
	if err != nil {
		t.Fatal(err)
	}
	general := "/v1/channels/" + rp.serverID + "/" + generalChat
	cases := []struct {
		method, path, body string
	}{
		{http.MethodGet, "/v1/rooms", ""},
		{http.MethodGet, "/v1/channels?rooms=1", ""},
		{http.MethodGet, general + "/mirror", ""},
		{http.MethodPost, general + "/comments", `{"generation":"0000000000000000","entries":[]}`},
		{http.MethodPost, "/v1/rooms", `{"title":"x"}`},
		{http.MethodPut, "/v1/direct/" + inst(0x11), ""},
		{http.MethodDelete, general + "/membership", ""},
		{http.MethodDelete, general + "?generation=0000000000000000", ""},
		{http.MethodPut, general + "/members", `{"members":[]}`},
	}
	for _, c := range cases {
		if status, _, body := call(rp.h, c.method, c.path, rogue, c.body); status != http.StatusUnauthorized {
			t.Errorf("%s %s as the server-ID seat: %d %s, want 401", c.method, c.path, status, body)
		}
	}
	callOK(t, rp.h, http.MethodGet, general+"/mirror", ada, "")
	// general counts the seats that can authenticate: ada only.
	if got := callOK(t, rp.h, http.MethodGet, "/v1/rooms", ada, ""); !strings.Contains(got, `"member_count":1,"joined":true`) {
		t.Fatalf("general counts the server-ID seat: %s", got)
	}
}
