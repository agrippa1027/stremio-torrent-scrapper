package torbox

import "testing"

func TestSelectFile(t *testing.T) {
	episode := Playback{Season: 5, Episode: 16}
	wanted := TorrentFile{ID: 0, Name: "Season 05/S05E16.mkv", Size: 30}
	wrong := TorrentFile{ID: 1, ShortName: "Show.S05E15.mp4", Size: 50}
	sample := TorrentFile{ID: 2, Name: "Extras/S05E16.mkv", Size: 100}
	unmarked := TorrentFile{ID: 3, Name: "video.webm", Size: 60}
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
		{"single unmarked", Playback{Season: 5, Episode: 16, SingleEpisode: true}, []TorrentFile{unmarked}, 3},
		{"explicit mismatch", Playback{Season: 5, Episode: 16, SingleEpisode: true}, []TorrentFile{wrong}, -1},
		{"specials", Playback{Season: 0, Episode: 1}, []TorrentFile{{ID: 4, Name: "Show.S00E01.M4V"}, wrong}, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tc.p.SelectFile(tc.files)
			if ok != (tc.id >= 0) || (ok && got.ID != tc.id) {
				t.Fatalf("got %+v, %v, want id %d", got, ok, tc.id)
			}
		})
	}
}
