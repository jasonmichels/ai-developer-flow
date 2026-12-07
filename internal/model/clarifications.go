package model

import (
	"regexp"
	"strings"
)

var (
	questionBullet    = regexp.MustCompile(`^(?:[-*+]|[0-9]+[.)])[ \t]+(.*)$`)
	suggestionHeading = regexp.MustCompile(`^(?:(?:non[- ]?blocking|optional|proposed|additional) )?(?:suggestions?|recommendations?)$`)
	questionHeading   = regexp.MustCompile(`^(?:(?:blocking|non[- ]?blocking|open|clarification|follow[- ]?up|required|stakeholder) )?questions?$`)
	questionEmphasis  = regexp.MustCompile("`([^`]+)`|" + `\*\*([^*]+)\*\*|\*([^*]+)\*|\b__([^_]+)__\b|\b_([^_]+)_\b`)
)

// ClarificationPrompts derives stable form labels from the report used for
// stakeholder correspondence. Existing reviews can contain plain prose or lists.
func (r Requirements) ClarificationPrompts() []string {
	var prompts, prose []string
	for _, question := range r.BlockingQuestions {
		if q := strings.TrimSpace(question); q != "" {
			prompts = append(prompts, questionEmphasis.ReplaceAllString(q, "$1$2$3$4$5"))
		}
	}
	if len(prompts) > 0 {
		return prompts
	}
	var lines []string
	listItem, skipSuggestions := false, false
	flush := func() {
		if len(lines) > 0 {
			prompt := strings.Join(lines, " ")
			if listItem || strings.Contains(prompt, "?") {
				prompts = append(prompts, prompt)
			} else {
				prose = append(prose, prompt)
			}
		}
		lines, listItem = nil, false
	}
	for _, raw := range strings.Split(r.Questions, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			if !listItem {
				flush()
			}
			continue
		}
		heading := strings.ToLower(strings.Trim(line, "#*_: \t"))
		if suggestionHeading.MatchString(heading) || questionHeading.MatchString(heading) || strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "##") {
			flush()
			skipSuggestions = suggestionHeading.MatchString(heading)
			continue
		}
		if skipSuggestions {
			continue
		}
		if match := questionBullet.FindStringSubmatch(line); match != nil {
			flush()
			listItem, line = true, match[1]
		} else if !listItem && len(lines) > 0 && strings.HasSuffix(lines[len(lines)-1], "?") && strings.Contains(line, "?") {
			flush()
		}
		lines = append(lines, questionEmphasis.ReplaceAllString(line, "$1$2$3$4$5"))
	}
	flush()
	if len(prompts) > 0 {
		return prompts
	}
	if len(prose) > 0 {
		return []string{strings.Join(prose, "\n\n")}
	}
	return []string{"What would you like to clarify about these requirements?"}
}
