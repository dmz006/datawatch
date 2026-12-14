// Source: the operation definition design (piece 58) and its done check: one definition appears as a chat command.
// Stand-ins: opstest.Registry and opstest.Route, not the daemon's own wiring; later real run: the first chat command a definition produces (design piece 58).

package router

import (
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/ops/opstest"
)

func TestSampleOperationOnChat(t *testing.T) {
	reg, err := opstest.Registry()
	if err != nil {
		t.Fatal(err)
	}
	def := opstest.Definition()
	saved := chatOps
	t.Cleanup(func() { chatOps = saved })
	chatOps = opsRegistry(def)

	want := Command{
		Type: CmdOperation, Text: def.Names.Chat.Reply.Title,
		RestMethod: def.Names.REST.Method, RestPath: def.Names.REST.Path,
		RestBody: `{"loud":true,"tags":["a","b"],"text":"hello there"}`,
	}
	if got := Parse("SAMPLE echo loud=true tags=a,b hello there"); !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse = %+v, want %+v", got, want)
	}
	// A line with no words for the rest field is still the sample's verb: the route, not the parser, refuses it.
	if got := Parse("sample echo"); got.Type != CmdOperation {
		t.Fatalf("a bare verb parsed as %q", got.Type)
	}

	web := httptest.NewServer(opstest.Route(reg))
	defer web.Close()
	reply := strings.Join(loopbackRouter(t, web).HandleTestMessage("sample echo loud=true tags=a,b hello there"), "\n")
	if !strings.HasSuffix(reply, "] sample echo\n{\"echo\":\"HELLO THERE\",\"tags\":[\"a\",\"b\"]}") {
		t.Fatalf("reply = %q, want the title and the sample's answer", reply)
	}
}
