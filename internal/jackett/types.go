package jackett

type QType string

const (
	QTypeMovie  QType = "movie"
	QTypeSeries QType = "series"
)

type Torrent struct {
	Title      string
	InfoHash   string
	Magnet     string
	Size       uint64
	Tracker    string
	Files      uint
	Seeds      uint
	Categories []uint
	Freeleech  bool
}

type SearchQuery struct {
	Type         QType
	Title        string
	Season       int
	Episode      int
	IncludePacks bool
}

type Options struct {
	BaseURL string
	APIKey  string
	Timeout int
}
