package oaichat

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	relaymedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/media"
)

func openAIMediaContentToGeminiParts(messages []dto.MediaContent) ([]dto.GeminiPart, error) {
	parts := make([]dto.GeminiPart, 0, len(messages))
	for index, message := range messages {
		switch message.Type {
		case dto.ContentTypeText:
			if message.Text != "" {
				parts = append(parts, dto.GeminiPart{Text: message.Text})
			}
		case dto.ContentTypeImageURL:
			image := message.GetImageMedia()
			if image == nil || strings.TrimSpace(image.Url) == "" {
				return nil, fmt.Errorf("content[%d] image_url.url is required", index)
			}
			part, err := openAIURLToGeminiMediaPart(image.Url, image.MimeType)
			if err != nil {
				return nil, fmt.Errorf("content[%d]: %w", index, err)
			}
			parts = append(parts, part)
		case dto.ContentTypeInputAudio:
			audio := message.GetInputAudio()
			if audio == nil || strings.TrimSpace(audio.Data) == "" || strings.TrimSpace(audio.Format) == "" {
				return nil, fmt.Errorf("content[%d] input_audio.data and format are required", index)
			}
			parts = append(parts, dto.GeminiPart{InlineData: &dto.GeminiInlineData{
				MimeType: "audio/" + strings.TrimPrefix(strings.ToLower(audio.Format), "audio/"),
				Data:     audio.Data,
			}})
		case dto.ContentTypeFile:
			file := message.GetFile()
			if file == nil {
				return nil, fmt.Errorf("content[%d] file is required", index)
			}
			if file.FileData != "" {
				if strings.TrimSpace(file.MimeType) == "" {
					return nil, fmt.Errorf("content[%d] file mime_type is required when file_data is used", index)
				}
				parts = append(parts, dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: file.MimeType, Data: file.FileData}})
			} else if strings.TrimSpace(file.FileUrl) != "" {
				parts = append(parts, dto.GeminiPart{FileData: &dto.GeminiFileData{MimeType: file.MimeType, FileUri: file.FileUrl}})
			} else {
				return nil, fmt.Errorf("content[%d] file requires file_data or file_url", index)
			}
		case dto.ContentTypeVideoUrl:
			video := message.GetVideoUrl()
			if video == nil || strings.TrimSpace(video.Url) == "" {
				return nil, fmt.Errorf("content[%d] video_url.url is required", index)
			}
			parts = append(parts, dto.GeminiPart{FileData: &dto.GeminiFileData{FileUri: video.Url}})
		default:
			return nil, fmt.Errorf("content[%d] type %q is not supported by Gemini", index, message.Type)
		}
	}
	return parts, nil
}

func openAIURLToGeminiMediaPart(url string, mimeType string) (dto.GeminiPart, error) {
	if strings.HasPrefix(strings.ToLower(url), "data:") {
		format, data, err := relaymedia.DecodeBase64FileData(url)
		if err != nil {
			return dto.GeminiPart{}, fmt.Errorf("invalid image data URL: %w", err)
		}
		return dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: format, Data: data}}, nil
	}
	return dto.GeminiPart{FileData: &dto.GeminiFileData{MimeType: mimeType, FileUri: url}}, nil
}
