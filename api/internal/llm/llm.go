// Package llm calls a local llama.cpp server (its OpenAI-style chat endpoint), with answers
// constrained to a JSON schema, and caches the answers: the same question gets the same answer
// without asking the model again.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/YUStulinu/atlas/api/internal/cache"
)

// Model answers a system and a user message with JSON matching a schema.
type Model interface {
	JSON(ctx context.Context, system, user string, schema any) (string, error)
	Name() string
}

type Server struct {
	URL   string
	model string
	http  *http.Client
	cache *cache.Cache
}

func NewServer(url, name string, c *cache.Cache) *Server {
	return &Server{URL: strings.TrimRight(url, "/"), model: name, http: &http.Client{Timeout: 5 * time.Minute}, cache: c}
}

func (s *Server) Name() string { return s.model }

func (s *Server) JSON(ctx context.Context, system, user string, schema any) (string, error) {
	sb, _ := json.Marshal(schema)
	key := cache.Key("llm", s.model, system, user, string(sb))
	if v, ok := s.cache.Get(key); ok {
		return v, nil
	}
	body, _ := json.Marshal(map[string]any{
		"messages":        []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": user}},
		"temperature":     0,
		"max_tokens":      700,
		"cache_prompt":    true,
		"response_format": map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "answer", "schema": schema}},
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("the language model server at %s is not answering: %w", s.URL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the language model server answered %s", resp.Status)
	}
	var r struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return "", err
	}
	if len(r.Choices) == 0 {
		return "", errors.New("the language model returned nothing")
	}
	out := r.Choices[0].Message.Content
	s.cache.Put(key, out)
	return out, nil
}

// Healthy reports whether the server is up.
func (s *Server) Healthy() bool {
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(s.URL + "/health")
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == http.StatusOK
}

// Scripted answers from a table (substring of the user message -> answer), for tests.
type Scripted map[string]string

func (s Scripted) Name() string { return "scripted" }

func (s Scripted) JSON(_ context.Context, _, user string, _ any) (string, error) {
	for k, v := range s {
		if strings.Contains(user, k) {
			return v, nil
		}
	}
	return "", errors.New("no scripted answer for: " + user)
}
