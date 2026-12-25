package media

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// MaxCaptionBytes caps one caption file.
const MaxCaptionBytes = 2 << 20

var (
	srtTime = regexp.MustCompile(`^(\d{1,2}):(\d{2}):(\d{2})[,.](\d{3})\s*-->\s*(\d{1,2}):(\d{2}):(\d{2})[,.](\d{3})`)
	vttTime = regexp.MustCompile(`^(?:(\d{1,2}):)?(\d{2}):(\d{2})\.(\d{3})\s+-->\s+(?:(\d{1,2}):)?(\d{2}):(\d{2})\.(\d{3})(\s.*)?$`)
	tagRe   = regexp.MustCompile(`<[^>]*>`)
)

// Cue is one caption: start and end in milliseconds, and plain text lines.
type Cue struct {
	Start, End int64
	Text       []string
}

// ParseCaptions reads an SRT or WebVTT file into cues. Markup is reduced to plain text, so the
// output VTT can never carry styling, regions or HTML into the player.
func ParseCaptions(raw []byte) ([]Cue, error) {
	if len(raw) > MaxCaptionBytes {
		return nil, errors.New("caption file too large")
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) {
		return nil, errors.New("caption file must be UTF-8")
	}
	s := strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\r", "\n")
	isVTT := strings.HasPrefix(s, "WEBVTT")
	var cues []Cue
	for _, block := range strings.Split(s, "\n\n") {
		lines := strings.Split(strings.Trim(block, "\n"), "\n")
		for i, ln := range lines {
			var c Cue
			var ok bool
			if isVTT {
				c, ok = parseVTTTime(ln)
			} else {
				c, ok = parseSRTTime(ln)
			}
			if !ok {
				continue
			}
			for _, t := range lines[i+1:] {
				t = strings.TrimSpace(tagRe.ReplaceAllString(t, ""))
				t = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&", "&nbsp;", " ").Replace(t)
				if t != "" {
					c.Text = append(c.Text, t)
				}
			}
			if len(c.Text) > 0 && c.End > c.Start {
				cues = append(cues, c)
			}
			break
		}
		if len(cues) > 20000 {
			return nil, errors.New("too many caption cues")
		}
	}
	if len(cues) == 0 {
		return nil, errors.New("no captions found (expected SRT or WebVTT)")
	}
	return cues, nil
}

func ms(h, m, s, f string) int64 {
	var hh, mm, ss, ff int64
	fmt.Sscan(orZero(h), &hh)
	fmt.Sscan(m, &mm)
	fmt.Sscan(s, &ss)
	fmt.Sscan(f, &ff)
	return ((hh*60+mm)*60+ss)*1000 + ff
}

func orZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

func parseSRTTime(ln string) (Cue, bool) {
	m := srtTime.FindStringSubmatch(strings.TrimSpace(ln))
	if m == nil {
		return Cue{}, false
	}
	return Cue{Start: ms(m[1], m[2], m[3], m[4]), End: ms(m[5], m[6], m[7], m[8])}, true
}

func parseVTTTime(ln string) (Cue, bool) {
	m := vttTime.FindStringSubmatch(strings.TrimSpace(ln))
	if m == nil {
		return Cue{}, false
	}
	return Cue{Start: ms(m[1], m[2], m[3], m[4]), End: ms(m[5], m[6], m[7], m[8])}, true
}

// WriteVTT renders cues as a clean WebVTT file, escaping text.
func WriteVTT(cues []Cue) []byte {
	var b bytes.Buffer
	b.WriteString("WEBVTT\n\n")
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	for _, c := range cues {
		fmt.Fprintf(&b, "%s --> %s\n", stamp(c.Start), stamp(c.End))
		for _, t := range c.Text {
			b.WriteString(esc.Replace(strings.ReplaceAll(t, "-->", "->")))
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	return b.Bytes()
}

func stamp(ms int64) string {
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// ValidLang reports whether s looks like a BCP 47 language tag RayTube accepts ("en", "pt-BR").
func ValidLang(s string) bool {
	return regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8}){0,2}$`).MatchString(s)
}

// CutCues keeps the cues inside start..end seconds and moves them to the cut's own clock.
func CutCues(cues []Cue, start, end float64) []Cue {
	a, b := int64(start*1000), int64(end*1000)
	var out []Cue
	for _, c := range cues {
		if c.End <= a || c.Start >= b {
			continue
		}
		c.Start, c.End = max(c.Start, a)-a, min(c.End, b)-a
		out = append(out, c)
	}
	return out
}
