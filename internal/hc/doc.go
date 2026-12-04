package hc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/EstebanForge/couch-pi/internal/driver"
)

// appDocName is the document the herdr desktop app keeps per machine:
// its spaces, tabs and pane splits (ADR-0011). Couch Pi reads it and
// never writes it: doc.set is newest-wins with no merge, so a write
// here could clobber the app's own edits.
const appDocName = "herdr-app"

// Space is one space from the herdr-app document.
type Space = driver.Space

// docTab is the slice of a doc tab Couch Pi needs.
type docTab struct {
	ID   string     `json:"id"`
	Root docTabRoot `json:"root"`
}

// docTabRoot carries the tab's pane blocks; a space-pin block names
// the folder the space is pinned to.
type docTabRoot struct {
	Children []docBlock `json:"children"`
}

type docBlock struct {
	Type    string `json:"type"`
	Content struct {
		Mod   string `json:"mod"`
		Props struct {
			Folder string `json:"folder"`
			Space  string `json:"space"`
		} `json:"props"`
	} `json:"content"`
}

// pinOwnsSpace matches a pin's space reference to a space id: the pin
// may carry a machine prefix ("machine/<id>") on a federated doc.
func pinOwnsSpace(spaceID, pinSpace string) bool {
	return pinSpace == spaceID || strings.HasSuffix(pinSpace, "/"+spaceID)
}

// DocGet reads one core document and its version. A name never
// written comes back as a nil value (version zero), not an error.
func (c *Client) DocGet(ctx context.Context, name string) (json.RawMessage, error) {
	res, err := c.call(ctx, "doc.get", map[string]any{"name": name}, 0)
	if err != nil {
		return nil, err
	}
	var out struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, fmt.Errorf("hc: decode doc.get %s: %w", name, err)
	}
	return out.Value, nil
}

// Spaces lists the spaces in the app document. Tolerant parse: a
// missing or malformed document degrades to an empty list, and one
// junk entry never sinks the rest.
func (c *Client) Spaces(ctx context.Context) ([]Space, error) {
	raw, err := c.DocGet(ctx, appDocName)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return []Space{}, nil
	}
	var doc struct {
		Spaces []json.RawMessage `json:"spaces"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return []Space{}, nil
	}
	out := make([]Space, 0, len(doc.Spaces))
	for _, rawSpace := range doc.Spaces {
		var s struct {
			Space
			Tabs []docTab `json:"tabs"`
		}
		if json.Unmarshal(rawSpace, &s) != nil || s.ID == "" {
			continue
		}
		if len(s.Tabs) > 0 {
			s.FirstTab = s.Tabs[0].ID
		}
		for _, tab := range s.Tabs {
			for _, b := range tab.Root.Children {
				if b.Content.Mod != "space-pin" || !pinOwnsSpace(s.ID, b.Content.Props.Space) {
					continue
				}
				if s.PinFolder == "" {
					s.PinFolder = b.Content.Props.Folder
				}
			}
		}
		out = append(out, s.Space)
	}
	return out, nil
}
