package memory

import "github.com/enoraminc/advanceai/core"

// EstimateTokens returns a rough token count for content using the
// chars/4 heuristic. Returns 0 for empty content.
func EstimateTokens(content string) int {
	return len(content) / 4
}

// SelectWithinBudget selects messages from a newest-first ordered slice,
// keeping only those that fit within maxTokens. Messages are returned in
// their original order (newest-first); the caller is responsible for
// reversing if chronological order is needed.
func SelectWithinBudget(messages []core.Message, maxTokens int) []core.Message {
	var selected []core.Message
	totalTokens := 0

	for _, msg := range messages {
		if totalTokens+msg.TokenCount > maxTokens {
			break
		}
		totalTokens += msg.TokenCount
		selected = append(selected, msg)
	}

	return selected
}

// ReverseMessages reverses a slice of messages in place.
func ReverseMessages(messages []core.Message) {
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
}
