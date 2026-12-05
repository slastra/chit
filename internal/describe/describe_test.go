package describe

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/slastra/chit/internal/protocol"
)

// The fixture and its sentences are shared with the app's Dart port
// (app/test/describe_test.go reads testdata/sentences.json), so the desk's
// toasts and the phone's notifications say the same thing. Regenerate the
// sentences after changing the describer: CHIT_UPDATE=1 go test.
func TestSentencesMatchTheGolden(t *testing.T) {
	var fx struct {
		Me       string            `json:"me"`
		Names    map[string]string `json:"names"`
		Snapshot protocol.Snapshot `json:"snapshot"`
		Changes  []protocol.Change `json:"changes"`
	}
	raw, err := os.ReadFile("testdata/fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	w := New(&fx.Snapshot, fx.Names, fx.Me)
	type line struct {
		Note     string `json:"note"`
		Sentence string `json:"sentence"`
	}
	var got []line
	for _, c := range fx.Changes {
		note := w.NoteOf(c)
		got = append(got, line{Note: note, Sentence: w.Describe(c)})
	}
	out, _ := json.MarshalIndent(got, "", "  ")
	if os.Getenv("CHIT_UPDATE") != "" {
		if err := os.WriteFile("testdata/sentences.json", append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/sentences.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(append(out, '\n')) {
		t.Fatalf("sentences changed; got\n%s", out)
	}
}

func TestDescribeSensitive(t *testing.T) {
	snap := &protocol.Snapshot{
		Notes: []protocol.Note{{ID: "note00000000001", Title: "House Wi-Fi"}},
	}
	w := New(snap, map[string]string{"u1": "Shaun", "u2": "Angelica"}, "u1")

	cases := []struct {
		name string
		c    protocol.Change
		want string
	}{
		{
			name: "human lock",
			c:    protocol.Change{Kind: protocol.KindSet, Collection: protocol.Notes, Record: "note00000000001", Field: "sensitive", Value: json.RawMessage(`"user"`), By: "u2"},
			want: "Angelica marked House Wi-Fi sensitive",
		},
		{
			name: "owner clear",
			c:    protocol.Change{Kind: protocol.KindSet, Collection: protocol.Notes, Record: "note00000000001", Field: "sensitive", Value: json.RawMessage(`"off"`), By: "u1"},
			want: "You cleared sensitive on House Wi-Fi",
		},
		{
			name: "silent server auto flag",
			c:    protocol.Change{Kind: protocol.KindSet, Collection: protocol.Notes, Record: "note00000000001", Field: "sensitive", Value: json.RawMessage(`"auto"`), By: ""},
			want: "",
		},
	}
	for _, tc := range cases {
		if got := w.Describe(tc.c); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
