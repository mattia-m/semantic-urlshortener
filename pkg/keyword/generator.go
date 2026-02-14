package keyword

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/sashabaranov/go-openai"
)

var validKeyword = regexp.MustCompile(`^[a-z0-9]+$`)

type Generator struct {
	client *openai.Client
}

func NewGenerator(apiKey string) *Generator {
	return &Generator{
		client: openai.NewClient(apiKey),
	}
}

func (g *Generator) GenerateKeyword(ctx context.Context, title, description, keywords string, exclude []string) (string, error) {
	rules := "Rules:\n" +
		"1. Return ONLY the word, nothing else\n" +
		"2. Word must be a simple noun\n" +
		"3. Word must be lowercase\n" +
		"4. No special characters or spaces\n" +
		"5. Maximum 15 characters\n"

	if len(exclude) > 0 {
		rules += fmt.Sprintf("6. Do NOT use any of these words: %s\n", strings.Join(exclude, ", "))
	}

	prompt := fmt.Sprintf(
		"Generate a single, simple English word (noun) that best describes this website.\n\n"+
			"Title: %s\n"+
			"Description: %s\n"+
			"Keywords: %s\n\n"+
			"%s",
		title, description, keywords, rules,
	)

	req := openai.ChatCompletionRequest{
		Model: "gpt-4o-mini",
		Messages: []openai.ChatCompletionMessage{
			{
				Role:    openai.ChatMessageRoleSystem,
				Content: "You are a URL keyword generator. You generate single-word keywords that describe websites.",
			},
			{
				Role:    openai.ChatMessageRoleUser,
				Content: prompt,
			},
		},
		MaxTokens:   10,
		Temperature: 0.3,
	}

	ctxWithTimeout, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	resp, err := g.client.CreateChatCompletion(ctxWithTimeout, req)
	if err != nil {
		return "", fmt.Errorf("failed to generate keyword: %w", err)
	}

	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("no keyword generated")
	}

	keyword := strings.TrimSpace(resp.Choices[0].Message.Content)
	keyword = strings.ToLower(keyword)

	if len(keyword) == 0 || len(keyword) > 15 || !validKeyword.MatchString(keyword) {
		return "", fmt.Errorf("invalid keyword generated: %s", keyword)
	}

	return keyword, nil
}
