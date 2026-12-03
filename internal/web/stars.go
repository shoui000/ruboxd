package web

import (
	"math"
	"strconv"
	"strings"
)

// StarInput is the half-star rating input (SPEC §11.2): a group of 10 radio
// buttons, values 1..10 in rating_x2, styled as 5 stars. It works without
// JavaScript and with the keyboard (arrow keys move through the radios).
type StarInput struct {
	Name     string // form field; also the prefix of the element ids
	Legend   string // visible label of the group, e.g. "Nota geral"
	Value    int    // checked rating_x2, 0 for none
	Required bool   // the overall rating is required
	Small    bool   // 24px stars of the quick per-dish rating; default 44px
	// Clearable adds a "Sem nota" choice, so an optional rating can be
	// removed without JavaScript.
	Clearable bool
}

// StarOption is one radio of a StarInput.
type StarOption struct {
	ID      string
	Value   int
	Label   string // read by screen readers: "3,5 estrelas"
	Checked bool
}

// Options returns the 10 radios, from half a star to five stars.
func (s StarInput) Options() []StarOption {
	opts := make([]StarOption, 10)
	for v := 1; v <= 10; v++ {
		opts[v-1] = StarOption{
			ID:      s.Name + "-" + strconv.Itoa(v),
			Value:   v,
			Label:   starsLabel(v),
			Checked: v == s.Value,
		}
	}
	return opts
}

// ClearID is the id of the "Sem nota" radio.
func (s StarInput) ClearID() string { return s.Name + "-0" }

// formatStars converts rating_x2 to the stars shown in the UI, always with
// one decimal as in the mockups: 7 -> "3,5", 8 -> "4,0".
func formatStars(x2 int) string {
	if x2%2 == 1 {
		return strconv.Itoa(x2/2) + ",5"
	}
	return strconv.Itoa(x2/2) + ",0"
}

// spokenStars is formatStars without the ",0" that a screen reader would
// read aloud: 8 -> "4", 7 -> "3,5".
func spokenStars(x2 int) string {
	return strings.TrimSuffix(formatStars(x2), ",0")
}

// formatAvgStars converts an average rating_x2 to stars with one decimal,
// pt-BR style, rounding halves up as people expect: 6.5 -> 3.25 -> "3,3".
func formatAvgStars(x2 float64) string {
	tenths := math.Round(x2 / 2 * 10)
	return strings.Replace(strconv.FormatFloat(tenths/10, 'f', 1, 64), ".", ",", 1)
}

// starsLabel reads a rating aloud: plural only from 2 stars ("1,5 estrela").
func starsLabel(x2 int) string {
	if x2 < 4 {
		return spokenStars(x2) + " estrela"
	}
	return spokenStars(x2) + " estrelas"
}
