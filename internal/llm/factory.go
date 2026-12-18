package llm

import (
	"fmt"

	"logsentinel/internal/model"
)

func NewProviderFromProfile(p model.LLMProfile) (Provider, error) {
	switch p.ProviderType {
	case model.LLMProviderOpenAICompat, "":
		baseURL := p.BaseURL
		if baseURL == "" && p.IsLocal {
			baseURL = "http://localhost:11434/v1"
		}
		return NewOpenAICompatProvider(baseURL, p.APIKey, p.Model, p.TimeoutSec), nil
	case model.LLMProviderAnthropic:
		return NewAnthropicProvider(p.BaseURL, p.APIKey, p.Model, p.TimeoutSec), nil
	case model.LLMProviderCodexCLI:
		return nil, fmt.Errorf("профиль Codex CLI входит по ссылке и правит код через Codex. Для разбора логов выберите профиль с API-ключом")
	case model.LLMProviderCursorCLI:
		return nil, fmt.Errorf("профиль Cursor входит через Cursor CLI и правит код через agent. Для разбора логов выберите профиль с API-ключом")
	default:
		return nil, fmt.Errorf("unsupported llm provider type: %s", p.ProviderType)
	}
}
