package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	devinListing = "https://raw.githubusercontent.com/router-for-me/CLIProxyAPI/main/internal/registry/models/devin_models.json"
	devinSitemap = "https://devin.ai/sitemap.xml"
	devinBlog    = "https://devin.ai/blog/"
)

var devinFamily = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,95}$`)

// Aggregated families are hints only. Never feed these into compareInventory:
// a proxy's reasoning levels do not establish native Devin variant IDs.
func devinLeads(ctx context.Context, files fs.FS, fetch fetchFunc) sourceReport {
	r := sourceReport{Name: "devin-families", Harness: "devin", URL: devinListing, Status: "no-drift"}
	body, err := readBounded(files, catalogPath("devin"))
	var c catalog
	if err != nil || yaml.Unmarshal(body, &c) != nil || c.Schema != 1 || c.Harness != "devin" || len(c.Surfaces) == 0 {
		r.add("unknown", "catalog.invalid", "", "Cannot compare Devin families with the local catalog.")
		return r
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var listing struct {
		Devin []struct {
			ID string `json:"id"`
		} `json:"devin"`
	}
	data, err := fetch(ctx, devinListing)
	if err != nil {
		r.add("unknown", "source.fetch-failed", "", "Devin family listing unavailable.")
		return r
	}
	r.BodySHA256 = digest(data.Body)
	if json.Unmarshal(data.Body, &listing) != nil || len(listing.Devin) > 500 {
		r.add("unknown", "source.inventory-unparsed", "", "Invalid Devin family listing.")
		return r
	}
	seen := map[string]bool{}
	for _, model := range c.Models {
		for _, spelling := range append(model.Aliases, model.Model) {
			seen[strings.ReplaceAll(spelling, ".", "-")] = true
		}
	}
	var sitemap struct {
		Locations []string `xml:"url>loc"`
	}
	index, err := fetch(ctx, devinSitemap)
	links := map[string]bool{}
	if err != nil || xml.Unmarshal(index.Body, &sitemap) != nil || len(sitemap.Locations) == 0 {
		r.add("unknown", "source.fetch-failed", "", "Devin release index unavailable; leads are unconfirmed.")
	} else {
		for _, loc := range sitemap.Locations {
			links[loc] = true
		}
	}
	valid, remaining := false, 8
	for _, family := range listing.Devin {
		id := family.ID
		if !devinFamily.MatchString(id) || strings.HasPrefix(id, "fusion-") {
			continue
		}
		valid = true
		if seen[id] {
			continue
		}
		seen[id] = true
		url := devinBlog + id
		if links[url] && remaining > 0 {
			remaining--
			page, err := fetch(ctx, url)
			if err == nil && page.URL == url && announcesCLI(page.Body, id) {
				r.add("drift", "devin.release", id, "Devin CLI availability announced at "+url+"; verify native selectors.")
				continue
			}
		}
		r.add("drift", "devin.unconfirmed", id, "Third-party family only; verify Devin CLI availability and selectors.")
	}
	if !valid {
		r.add("unknown", "source.inventory-unparsed", "", "No usable Devin family IDs.")
	}
	return r
}

func announcesCLI(body []byte, id string) bool {
	text, err := documentText(body)
	if err != nil {
		return false
	}
	family := strings.ReplaceAll(regexp.QuoteMeta(id), "-", `[-. ]`)
	announcement := `(?i)(^| )` + family + ` is (now )?(live|available) in (Devin Desktop and )?Devin CLI\b`
	return regexp.MustCompile(announcement).MatchString(text)
}
