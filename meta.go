package raytube

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/raytube/internal/media"
)

// Categories and Licences are the closed lists a video picks from, by stable id. The pages show
// their own labels for them.
var (
	Categories = []string{"animation", "art", "autos", "comedy", "education", "film", "food", "gaming", "howto", "music",
		"nature", "news", "people", "science", "sports", "talks", "travel", "other"}
	Licences = []string{"reserved", "cc-by", "cc-by-sa", "cc-by-nd", "cc-by-nc", "cc-by-nc-sa", "cc-by-nc-nd", "cc0"}
)

// Comment policies of a video or channel.
const (
	CommentsOpen = "registered" // anyone with a name on this node
	CommentsHeld = "held"       // the creator approves each one first
	CommentsOff  = "off"
)

// Details are the optional facts about a video. nil fields stay as they are.
type Details struct {
	Tags       *[]string          `json:"tags"`
	Category   *string            `json:"category"`
	Language   *string            `json:"language"`
	Licence    *string            `json:"licence"`
	Sensitive  *string            `json:"sensitive"`
	NoDownload *bool              `json:"no_download"`
	Comments   *string            `json:"comments"`
	Chapters   *[]catalog.Chapter `json:"chapters"`
	Pinned     *bool              `json:"pinned"`
}

// apply checks d and copies it into v. v is unchanged when it returns an error.
func (d Details) apply(v *Video) error {
	n := *v
	if d.Tags != nil {
		var tags []string
		for _, t := range *d.Tags {
			t = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#")))
			if t == "" || slices.Contains(tags, t) {
				continue
			}
			if err := checkText(t, 1, 40, "each tag"); err != nil {
				return err
			}
			tags = append(tags, t)
		}
		if len(tags) > 15 {
			return errf("bad_request", "at most 15 tags")
		}
		n.Tags = tags
	}
	if d.Category != nil {
		if *d.Category != "" && !slices.Contains(Categories, *d.Category) {
			return errf("bad_request", "unknown category %q", *d.Category)
		}
		n.Category = *d.Category
	}
	if d.Language != nil {
		if *d.Language != "" && !media.ValidLang(*d.Language) {
			return errf("bad_request", "language must be a tag like en or pt-BR")
		}
		n.Language = *d.Language
	}
	if d.Licence != nil {
		if *d.Licence != "" && !slices.Contains(Licences, *d.Licence) {
			return errf("bad_request", "unknown licence %q", *d.Licence)
		}
		n.Licence = *d.Licence
	}
	if d.Sensitive != nil {
		if err := checkText(*d.Sensitive, 0, 200, "the content warning"); err != nil {
			return err
		}
		n.Sensitive = strings.TrimSpace(*d.Sensitive)
	}
	if d.NoDownload != nil {
		n.NoDownload = *d.NoDownload
	}
	if d.Comments != nil {
		if !validCommentPolicy(*d.Comments) {
			return errf("bad_request", "comments must be registered, held, off or empty for the channel's default")
		}
		n.Comments = *d.Comments
	}
	if d.Chapters != nil {
		if len(*d.Chapters) > 100 {
			return errf("bad_request", "at most 100 chapters")
		}
		last := -1.0
		var chs []catalog.Chapter
		for i, c := range *d.Chapters {
			c.Title = strings.TrimSpace(c.Title)
			if err := checkText(c.Title, 1, 100, "each chapter name"); err != nil {
				return err
			}
			if c.At < 0 || c.At <= last || (i == 0 && c.At != 0) {
				return errf("bad_request", "chapters start at 0:00 and go up in time")
			}
			if v.Duration > 0 && c.At >= v.Duration {
				return errf("bad_request", "chapter %q starts after the end of the video", c.Title)
			}
			last = c.At
			chs = append(chs, c)
		}
		n.Chapters = chs
	}
	if d.Pinned != nil {
		n.Pinned = *d.Pinned
	}
	*v = n
	return nil
}

func validCommentPolicy(p string) bool {
	return p == "" || p == CommentsOpen || p == CommentsHeld || p == CommentsOff
}

var stampRe = regexp.MustCompile(`^\s*[(\[]?(?:(\d{1,2}):)?(\d{1,2}):(\d{2})[)\]]?\s*(?:[-–—:|]\s*)?(\S.*)$`)

// DescriptionChapters reads chapters from a description the way YouTube does: lines that start
// with a time, the first at 0:00, at least three, in order, each 10 seconds or longer.
func DescriptionChapters(desc string, duration float64) []catalog.Chapter {
	var out []catalog.Chapter
	for _, ln := range strings.Split(desc, "\n") {
		m := stampRe.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		s, _ := strconv.Atoi(m[3])
		at := float64(h*3600 + mi*60 + s)
		if s > 59 || len(out) == 0 && at != 0 || len(out) > 0 && at < out[len(out)-1].At+10 || duration > 0 && at >= duration {
			return nil
		}
		t := []rune(strings.TrimSpace(m[4]))
		out = append(out, catalog.Chapter{At: at, Title: string(t[:min(len(t), 100)])})
	}
	if len(out) < 3 || len(out) > 100 {
		return nil
	}
	return out
}

// chapters are the ones the creator set, or else the ones in the description.
func (v *Video) chapters() []catalog.Chapter {
	if len(v.Chapters) > 0 {
		return v.Chapters
	}
	return DescriptionChapters(v.Description, v.Duration)
}

// matchesWords reports whether text holds one of words (whole words or phrases, any case).
func matchesWords(text string, words []string) bool {
	norm := func(s string) string {
		return " " + strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127)
		}), " ") + " "
	}
	t := norm(text)
	for _, w := range words {
		if n := norm(w); strings.TrimSpace(n) != "" && strings.Contains(t, n) {
			return true
		}
	}
	return false
}

func cleanWords(in []string) ([]string, error) {
	out := []string{}
	for _, w := range in {
		w = strings.ToLower(strings.TrimSpace(w))
		if w == "" || slices.Contains(out, w) {
			continue
		}
		if len(w) > 60 || len(out) >= 500 {
			return nil, errf("bad_request", "at most 500 blocked words of up to 60 characters")
		}
		out = append(out, w)
	}
	return out, nil
}
