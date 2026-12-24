// Package semantic finds labelled briefs that resemble a new one, with a
// local TF-IDF index: no model, no network, no hosted vector database. Its
// neighbours are a routing hint only. They never authorize edits and never
// say whether work is correct.
package semantic

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Doc is one labelled brief.
type Doc struct {
	ID, Kind, Text         string
	Complexity, Risk, Tier string
}

// Neighbour is a similar labelled brief.
type Neighbour struct {
	ID         string  `json:"id"`
	Similarity float64 `json:"similarity"`
	Kind       string  `json:"kind"`
	Complexity string  `json:"complexity,omitempty"`
	Risk       string  `json:"risk,omitempty"`
	Tier       string  `json:"tier,omitempty"`
}

// Index is a TF-IDF index over labelled briefs.
type Index struct {
	docs []Doc
	vecs []map[string]float64
	idf  map[string]float64
}

var wordRE = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]*`)

var stop = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`the and for with that this from into onto when then than are was were will
		would should could can not but all any each its it's our your their them they you has have had been being
		done budget evidence required task attempt attempts file files test tests pass passes make sure use using
		only also just more most less such via per out off over under about after before what which who how why`) {
		stop[w] = true
	}
}

// splitIdent breaks camelCase and digits apart: "parseHTTPHeader2" -> parse, http, header.
func splitIdent(w string) []string {
	var parts []string
	start := 0
	r := []rune(w)
	for i := 1; i < len(r); i++ {
		lowerToUpper := unicode.IsLower(r[i-1]) && unicode.IsUpper(r[i])
		acronymEnd := i+1 < len(r) && unicode.IsUpper(r[i-1]) && unicode.IsUpper(r[i]) && unicode.IsLower(r[i+1])
		if lowerToUpper || acronymEnd || unicode.IsDigit(r[i]) != unicode.IsDigit(r[i-1]) {
			parts = append(parts, string(r[start:i]))
			start = i
		}
	}
	return append(parts, string(r[start:]))
}

// Tokens are the brief's terms: lower case, identifiers split, short and
// common words dropped, and a crude plural strip.
func Tokens(text string) []string {
	var out []string
	add := func(w string) {
		w = strings.ToLower(w)
		if len(w) > 4 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = w[:len(w)-1]
		}
		if len(w) >= 3 && !stop[w] && !isNumber(w) {
			out = append(out, w)
		}
	}
	for _, m := range wordRE.FindAllString(text, -1) {
		parts := splitIdent(m)
		if len(parts) > 1 {
			add(m)
		}
		for _, p := range parts {
			add(p)
		}
	}
	return out
}

func isNumber(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func termFreq(tokens []string) map[string]float64 {
	tf := map[string]float64{}
	for _, t := range tokens {
		tf[t]++
	}
	for t, n := range tf {
		tf[t] = 1 + math.Log(n)
	}
	return tf
}

// Build indexes the docs.
func Build(docs []Doc) *Index {
	ix := &Index{docs: docs, idf: map[string]float64{}}
	tfs := make([]map[string]float64, len(docs))
	df := map[string]int{}
	for i, d := range docs {
		tfs[i] = termFreq(Tokens(d.Text))
		for t := range tfs[i] {
			df[t]++
		}
	}
	n := float64(len(docs))
	for t, c := range df {
		ix.idf[t] = math.Log((1+n)/(1+float64(c))) + 1
	}
	for _, tf := range tfs {
		ix.vecs = append(ix.vecs, ix.weigh(tf))
	}
	return ix
}

func (ix *Index) weigh(tf map[string]float64) map[string]float64 {
	v := map[string]float64{}
	norm := 0.0
	for t, w := range tf {
		idf, ok := ix.idf[t]
		if !ok {
			continue // a term no labelled brief has cannot match anything
		}
		v[t] = w * idf
		norm += v[t] * v[t]
	}
	norm = math.Sqrt(norm)
	for t := range v {
		v[t] /= norm
	}
	return v
}

// Len is the number of indexed briefs.
func (ix *Index) Len() int { return len(ix.docs) }

// Similar is the k most similar briefs of the same kind at or above min, best first.
func (ix *Index) Similar(text, kind string, k int, min float64) []Neighbour {
	q := ix.weigh(termFreq(Tokens(text)))
	var out []Neighbour
	for i, d := range ix.docs {
		if kind != "" && d.Kind != kind {
			continue
		}
		sim := 0.0
		for t, w := range q {
			sim += w * ix.vecs[i][t]
		}
		if sim >= min && sim > 0 {
			out = append(out, Neighbour{ID: d.ID, Similarity: math.Round(sim*1000) / 1000, Kind: d.Kind,
				Complexity: d.Complexity, Risk: d.Risk, Tier: d.Tier})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Similarity > out[b].Similarity })
	if len(out) > k {
		out = out[:k]
	}
	return out
}

// Vote is the similarity-weighted majority tier among the neighbours that
// have one, with its share of the weight; "" when none has a tier.
func Vote(ns []Neighbour) (string, float64) {
	weight := map[string]float64{}
	total := 0.0
	for _, n := range ns {
		if n.Tier == "" {
			continue
		}
		weight[n.Tier] += n.Similarity
		total += n.Similarity
	}
	best, bestW := "", 0.0
	for t, w := range weight {
		if w > bestW || (w == bestW && t < best) {
			best, bestW = t, w
		}
	}
	if total == 0 {
		return "", 0
	}
	return best, math.Round(1000*bestW/total) / 1000
}
