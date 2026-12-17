package media

import (
	"errors"
	"mime"
	"strings"
	"sync"

	"context"
	"github.com/QuantumNous/new-api/relaykit/types"
)

type MediaResolver struct {
	GetBase64Data        func(c context.Context, source types.FileSource, reason ...string) (string, string, error)
	DecodeBase64FileData func(base64String string) (string, string, error)
	// MimeTypeByExtension maps a file extension (with or without the leading
	// dot) to a MIME type for content without an explicit one. Optional: a nil
	// hook falls back to the standard library table.
	MimeTypeByExtension func(ext string) string
}

var (
	mediaResolverMu sync.RWMutex
	mediaResolver   MediaResolver
)

func SetMediaResolver(resolver MediaResolver) {
	mediaResolverMu.Lock()
	defer mediaResolverMu.Unlock()

	mediaResolver = resolver
}

func ResolveBase64Data(c context.Context, source types.FileSource, reason ...string) (string, string, error) {
	mediaResolverMu.RLock()
	resolver := mediaResolver.GetBase64Data
	mediaResolverMu.RUnlock()
	if resolver == nil {
		return "", "", errors.New("relayconvert media resolver is not configured")
	}
	return resolver(c, source, reason...)
}

// MimeTypeByExtension resolves a file extension to a MIME type through the
// host-provided hook, falling back to mime.TypeByExtension.
func MimeTypeByExtension(ext string) string {
	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if ext == "" {
		return ""
	}
	mediaResolverMu.RLock()
	resolver := mediaResolver.MimeTypeByExtension
	mediaResolverMu.RUnlock()
	if resolver != nil {
		if mimeType := resolver(ext); mimeType != "" {
			return mimeType
		}
	}
	return mime.TypeByExtension("." + ext)
}

func DecodeBase64FileData(base64String string) (string, string, error) {
	mediaResolverMu.RLock()
	resolver := mediaResolver.DecodeBase64FileData
	mediaResolverMu.RUnlock()
	if resolver == nil {
		return "", "", errors.New("relayconvert media resolver is not configured")
	}
	return resolver(base64String)
}
