package routing

import "strings"

// A frame redirects the display of wires only. Ports bind to existing objects.
// Templates contain a typed copy of policy definitions and never node configs.
type Frame struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Items     []string `json:"items"`
	Collapsed bool     `json:"collapsed"`
	Input     string   `json:"input"`
	Output    string   `json:"output"`
	InLabel   string   `json:"inLabel"`
	OutLabel  string   `json:"outLabel"`
}
type Template struct {
	Frame  Frame  `json:"frame"`
	Policy Policy `json:"policy"`
}

func validFrame(f Frame) bool {
	if !strings.HasPrefix(f.ID, "frame:") || !idPattern.MatchString(strings.TrimPrefix(f.ID, "frame:")) || len(f.Items) == 0 || len(f.Items) > 512 || !ValidName(f.Name) || !ValidName(f.InLabel) || !ValidName(f.OutLabel) {
		return false
	}
	seen := map[string]bool{"": true}
	for _, key := range f.Items {
		if key == "" || key == "interface" || key == "default" || seen[key] || len(key) > 72 || !wirePattern.MatchString(key) || strings.Contains(key, "/") {
			return false
		}
		seen[key] = true
	}
	return seen[f.Input] && seen[f.Output]
}
func (l Layout) validateFrames(objects map[string]bool) bool {
	if len(l.Frames) > 128 || len(l.Templates) > 64 {
		return false
	}
	for _, f := range l.Frames {
		if !validFrame(f) || objects[f.ID] {
			return false
		}
		objects[f.ID] = true
	}
	for _, t := range l.Templates {
		if !validFrame(t.Frame) || !CheckShape(t.Policy, Layout{}) {
			return false
		}
	}
	return true
}
