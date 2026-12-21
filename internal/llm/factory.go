package llm

import (
	"fmt"

	"logsentinel/internal/model"
)

func NewProviderFromProfile(p model.LLMProfile) (Provider, error) {
	var inner Provider
	switch p.ProviderType {
	case model.LLMProviderOpenAICompat, "":
		baseURL := p.BaseURL
		if baseURL == "" && p.IsLocal {
			baseURL = "http://localhost:11434/v1"
		}
		inner = NewOpenAICompatProvider(baseURL, p.APIKey, p.Model, p.TimeoutSec)
	case model.LLMProviderAnthropic:
		inner = NewAnthropicProvider(p.BaseURL, p.APIKey, p.Model, p.TimeoutSec)
	case model.LLMProviderCodexCLI:
		return nil, fmt.Errorf("профиль Codex CLI входит по ссылке и правит код через Codex. Для разбора логов выберите профиль с API-ключом")
	case model.LLMProviderCursorCLI:
		return nil, fmt.Errorf("профиль Cursor входит через Cursor CLI и правит код через agent. Для разбора логов выберите профиль с API-ключом")
	default:
		return nil, fmt.Errorf("unsupported llm provider type: %s", p.ProviderType)
	}
	return NewContextGuard(inner, EffectiveContextWindow(p)), nil
}
