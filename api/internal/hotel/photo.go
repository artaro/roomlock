package hotel

// Photo points at one photo in two widths, as paths on the web app's origin
// (spec 020 R2). The files live in web/public/photos/.
type Photo struct {
	URL      string `json:"url"`      // 1280 x 720
	SmallURL string `json:"smallUrl"` // 640 x 360
}

// photoFor is the only place that knows where photos are served from, so
// moving them to a CDN changes this function and nothing else. The key is
// safe to put in a path: the database CHECK allows only [a-z0-9-]{1,40}.
func photoFor(key *string) *Photo {
	if key == nil {
		return nil
	}
	return &Photo{
		URL:      "/photos/" + *key + "-1280.webp",
		SmallURL: "/photos/" + *key + "-640.webp",
	}
}
