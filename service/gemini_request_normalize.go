package service

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

func prepareGeminiRequestForOpenAI(request *dto.GeminiChatRequest) (*dto.GeminiChatRequest, error) {
	if request == nil {
		return nil, fmt.Errorf("Gemini request is nil")
	}
	clone := *request
	clone.Contents = append([]dto.GeminiChatContent(nil), request.Contents...)
	reserved := make(map[string]bool)
	for _, content := range request.Contents {
		for _, part := range content.Parts {
			if part.FunctionCall != nil {
				if id := strings.TrimSpace(part.FunctionCall.ID); id != "" {
					if reserved[id] {
						return nil, fmt.Errorf("gemini functionCall id %q is duplicated", id)
					}
					reserved[id] = true
				}
			}
		}
	}
	type pendingCall struct{ id, name string }
	var pending []pendingCall
	seen := make(map[string]string)
	nextID := 1
	for contentIndex := range clone.Contents {
		content := &clone.Contents[contentIndex]
		if _, err := validateGeminiRoleForOpenAI(content.Role); err != nil {
			return nil, err
		}
		content.Role = strings.TrimSpace(content.Role)
		content.Parts = append([]dto.GeminiPart(nil), content.Parts...)
		for partIndex := range content.Parts {
			part := &content.Parts[partIndex]
			if part.FunctionCall != nil {
				call := *part.FunctionCall
				call.ID = strings.TrimSpace(call.ID)
				call.FunctionName = strings.TrimSpace(call.FunctionName)
				if call.ID == "" {
					for {
						call.ID = fmt.Sprintf("call_%d", nextID)
						nextID++
						if !reserved[call.ID] {
							reserved[call.ID] = true
							break
						}
					}
				}
				pending = append(pending, pendingCall{call.ID, call.FunctionName})
				seen[call.ID] = call.FunctionName
				part.FunctionCall = &call
			}
			if part.FunctionResponse != nil {
				response := *part.FunctionResponse
				id, idErr := normalizeGeminiFunctionResponseID(response.ID)
				if idErr != nil {
					return nil, idErr
				}
				response.Name = strings.TrimSpace(response.Name)
				match := -1
				for index, call := range pending {
					if (id != "" && call.id == id) || (id == "" && response.Name != "" && call.name == response.Name) {
						match = index
						break
					}
				}
				if match < 0 {
					if id != "" {
						if _, known := seen[id]; known {
							return nil, fmt.Errorf("gemini functionResponse has no pending functionCall id %q", id)
						}
						return nil, fmt.Errorf("gemini functionResponse references unknown functionCall id %q", id)
					}
					return nil, fmt.Errorf("gemini functionResponse %q cannot match a functionCall id", response.Name)
				}
				call := pending[match]
				if response.Name == "" {
					response.Name = call.name
				} else if response.Name != call.name {
					return nil, fmt.Errorf("gemini functionResponse %q does not match functionCall %q", response.Name, call.name)
				}
				var err error
				response.ID, err = common.Marshal(call.id)
				if err != nil {
					return nil, err
				}
				part.FunctionResponse = &response
				pending = append(pending[:match], pending[match+1:]...)
			}
		}
	}
	return &clone, nil
}
