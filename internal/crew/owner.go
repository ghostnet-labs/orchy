package crew

import (
	"regexp"
	"strings"
)

// Owner is what the crew calls the person, set before any crew starts.
// Without a name they are the person.
var Owner = ""

var thePerson = regexp.MustCompile(`\b[Tt]he person\b( who)?`)

// named puts the person's name into orchy's own words. What people, agents and
// repositories wrote is never put through it.
func named(text string) string {
	if Owner == "" {
		return text
	}
	return thePerson.ReplaceAllStringFunc(text, func(x string) string {
		if strings.HasSuffix(x, " who") {
			return Owner + ", who"
		}
		return Owner
	})
}

// callThem tells an agent the name, as earlier talk may lack it.
func callThem() string {
	if Owner == "" {
		return ""
	}
	return "\n\n# Whose room this is\n\nThis room is " + Owner + "'s. In everything you write to anyone in it, cards, contracts and reasons included, call them " + Owner + `, or "you" when it is to them; never "the person" or "the user". Where something here says "the person", it means ` + Owner + ". Keep the name out of what leaves the room: code, commits and pull requests."
}
