package team

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// goldenScenario runs one ordinary-channel scenario on p and returns the raw
// bodies a seat sees: hello, then GET /v1/channels without rooms=1 for the
// owner and for a member. withRooms, when set, runs after the ordinary state
// exists and before the bodies are read. The same file is compiled into the
// base tree to produce the expected bytes; it uses no room code itself.
func goldenScenario(t *testing.T, p *party, withRooms func(ada, ben string)) string {
	t.Helper()
	ada := p.seat(t, 0x11, "ada")
	ben := p.seat(t, 0x22, "ben")
	p.create(t, ada, inst(0x11), "main", "title-main")
	p.members(t, ada, inst(0x11), "main", inst(0x22), "")
	p.create(t, ada, inst(0x11), "second", "title-second")

	var mirror struct {
		Generation string `json:"generation"`
	}
	if err := json.Unmarshal([]byte(callOK(t, p.h, http.MethodGet, "/v1/channels/"+inst(0x11)+"/main/mirror", ada, "")), &mirror); err != nil {
		t.Fatal(err)
	}
	callOK(t, p.h, http.MethodPost, "/v1/channels/"+inst(0x11)+"/main/comments", ben,
		`{"generation":"`+mirror.Generation+`","entries":[{"key":"k1","body":{"text":"hi"}}]}`)

	if withRooms != nil {
		withRooms(ada, ben)
	}
	var out strings.Builder
	status, _, hello := call(p.h, http.MethodGet, "/v1/hello", "", "")
	if status != http.StatusOK {
		t.Fatalf("hello %d", status)
	}
	out.WriteString("hello " + string(hello) + "\n")
	out.WriteString("owner " + callOK(t, p.h, http.MethodGet, "/v1/channels", ada, "") + "\n")
	out.WriteString("member " + callOK(t, p.h, http.MethodGet, "/v1/channels", ben, "") + "\n")
	return out.String()
}
