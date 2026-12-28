package torbox

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

type cacheTransport string

func (data cacheTransport) RoundTrip(*http.Request) (*http.Response, error) {
	body := `{"success":true,"data":` + string(data) + `}`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestCheckCached(t *testing.T) {
	files := map[string][]TorrentFile{"abc": {{ID: new(1), Name: "movie.mkv"}}, "def": nil}
	for _, tc := range []struct {
		name string
		data cacheTransport
		want map[string][]TorrentFile
	}{
		{"list", `[{"hash":"ABC","files":[{"id":1,"name":"movie.mkv"}]},{"hash":"Def"}]`, files},
		{"by hash", `{"ABC":{"files":[{"id":1,"name":"movie.mkv"}]},"Def":{}}`, files},
		{"empty", `[]`, map[string][]TorrentFile{}},
		{"null", `null`, map[string][]TorrentFile{}},
		{"invalid list", `[{"files":false}]`, nil},
		{"invalid object", `{"ABC":false}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := New(Options{BaseURL: "https://torbox.test", APIKey: "token", Timeout: 1}, &http.Client{Transport: tc.data})
			if err != nil {
				t.Fatal(err)
			}
			got, err := client.CheckCached(t.Context(), []string{"abc", "def", "ghi"}, true)
			if (err != nil) != (tc.want == nil) || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, %v, want %#v", got, err, tc.want)
			}
		})
	}
}

func TestCheckCachedSkipsEmptyRequest(t *testing.T) {
	got, err := (&Client{}).CheckCached(t.Context(), nil, true)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("expected an empty map, got %#v, %v", got, err)
	}
}

func TestSelectFile(t *testing.T) {
	episode := Playback{Season: 5, Episode: 16}
	single := Playback{Season: 5, Episode: 16, SingleEpisode: true}
	wanted := TorrentFile{ID: new(0), Name: "Season 05/S05E16.mkv", Size: 30}
	wrong := TorrentFile{ID: new(1), ShortName: "Show.S05E15.mp4", Size: 50}
	sample := TorrentFile{ID: new(2), Name: "Extras/S05E16.mkv", Size: 100}
	unmarked := TorrentFile{ID: new(3), Name: "video.webm", Size: 60}
	for _, tc := range []struct {
		name  string
		p     Playback
		files []TorrentFile
		id    int
	}{
		{"zero id and smaller episode", episode, []TorrentFile{wrong, wanted, sample}, 0},
		{"missing episode", episode, []TorrentFile{wrong, sample, unmarked}, -1},
		{"unmarked pack", episode, []TorrentFile{unmarked}, -1},
		{"movie", Playback{}, []TorrentFile{wanted, sample, unmarked}, 3},
		{"single unmarked", single, []TorrentFile{unmarked, sample}, 3},
		{"explicit mismatch", single, []TorrentFile{wrong}, -1},
		{"ambiguous unmarked", single, []TorrentFile{unmarked, wrong}, -1},
		{"explicit match wins", single, []TorrentFile{unmarked, wanted}, 0},
		{"largest match", episode, []TorrentFile{wanted, {ID: new(5), ShortName: "S05E16.mp4", Size: 100}}, 5},
		{"specials", Playback{Season: 0, Episode: 1}, []TorrentFile{{ID: new(4), Name: "Show.S00E01.M4V"}, wrong}, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tc.p.SelectFile(tc.files)
			if ok != (tc.id >= 0) || (ok && (got.ID == nil || *got.ID != tc.id)) {
				t.Fatalf("got %+v, %v, want id %d", got, ok, tc.id)
			}
		})
	}
}
