package importers

import (
	"html"
	"regexp"
	"strings"
)

var (
	reInstructionBlock = regexp.MustCompile(`(?i)</?(?:p|div|li|ul|ol|h[1-6]|br)(?:\s[^>]*|\s*/?)>`)
	reInstructionTag   = regexp.MustCompile(`(?i)</?[a-z][a-z0-9:-]*(?:\s[^>]*|\s*/?)>`)
)

func plainInstruction(text string) string {
	text = reInstructionBlock.ReplaceAllString(text, " ")
	text = reInstructionTag.ReplaceAllString(text, "")
	return strings.Join(strings.Fields(html.UnescapeString(text)), " ")
}

func extractMethod(value any) []string {
	switch item := value.(type) {
	case string:
		if text := plainInstruction(item); text != "" {
			return []string{text}
		}
	case []any:
		var steps []string
		for _, child := range item {
			steps = append(steps, extractMethod(child)...)
		}
		return steps
	case map[string]any:
		if children, ok := item["itemListElement"]; ok {
			steps := extractMethod(children)
			if name := plainInstruction(extractFirstString(item["name"])); name != "" && len(steps) > 0 {
				steps[0] = strings.TrimSuffix(name, ":") + ": " + steps[0]
			}
			return steps
		}
		switch extractFirstString(item["@type"]) {
		case "", "HowToStep", "HowToDirection", "HowToTip":
			return extractMethod(extractFirstString(item["text"]))
		}
	}
	return nil
}
