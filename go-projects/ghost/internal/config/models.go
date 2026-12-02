package config

// DefaultModels maps each LLM provider to its default model.
// Shared by the Ghost control plane and CLI tools.
var DefaultModels = map[string]string{
	"gemini":    "gemini-3-flash-preview",
	"openai":    "gpt-6-luna",
	"anthropic": "claude-sonnet-4",
}
