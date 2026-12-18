package service

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

func TestGeminiResponseConversionPreservesMediaParts(t *testing.T) {
	message := dto.Message{Role: "assistant"}
	message.SetMediaContent([]dto.MediaContent{
		{Type: dto.ContentTypeText, Text: "caption"},
		{Type: dto.ContentTypeImageURL, ImageUrl: &dto.MessageImageUrl{Url: "data:image/png;base64,AAAA"}},
		{Type: dto.ContentTypeInputAudio, InputAudio: &dto.MessageInputAudio{Data: "BBBB", Format: "wav"}},
		{Type: dto.ContentTypeFile, File: &dto.MessageFile{FileData: "CCCC", MimeType: "application/pdf"}},
		{Type: dto.ContentTypeVideoUrl, VideoUrl: &dto.MessageVideoUrl{Url: "https://example.com/video.mp4"}},
	})
	response := &dto.OpenAITextResponse{Choices: []dto.OpenAITextResponseChoice{{Message: message, FinishReason: "stop"}}}
	result, err := ConvertResponse(nil, &relaycommon.RelayInfo{}, types.RelayFormatGemini, response)
	require.NoError(t, err)
	converted := result.Value.(*dto.GeminiChatResponse)
	require.Len(t, converted.Candidates, 1)
	parts := converted.Candidates[0].Content.Parts
	require.Len(t, parts, 5)
	require.Equal(t, "caption", parts[0].Text)
	require.Equal(t, &dto.GeminiInlineData{MimeType: "image/png", Data: "AAAA"}, parts[1].InlineData)
	require.Equal(t, &dto.GeminiInlineData{MimeType: "audio/wav", Data: "BBBB"}, parts[2].InlineData)
	require.Equal(t, &dto.GeminiInlineData{MimeType: "application/pdf", Data: "CCCC"}, parts[3].InlineData)
	require.Equal(t, "https://example.com/video.mp4", parts[4].FileData.FileUri)
}

func TestGeminiResponseConversionRejectsMalformedMedia(t *testing.T) {
	for _, part := range []dto.MediaContent{
		{Type: dto.ContentTypeImageURL},
		{Type: dto.ContentTypeInputAudio, InputAudio: &dto.MessageInputAudio{Data: "AAAA"}},
		{Type: dto.ContentTypeFile, File: &dto.MessageFile{FileData: "AAAA"}},
		{Type: dto.ContentTypeVideoUrl},
		{Type: "unknown_part"},
	} {
		t.Run(part.Type, func(t *testing.T) {
			message := dto.Message{Role: "assistant"}
			message.SetMediaContent([]dto.MediaContent{part})
			response := &dto.OpenAITextResponse{Choices: []dto.OpenAITextResponseChoice{{Message: message, FinishReason: "stop"}}}
			_, err := ConvertResponse(nil, &relaycommon.RelayInfo{}, types.RelayFormatGemini, response)
			require.Error(t, err)
		})
	}
}
