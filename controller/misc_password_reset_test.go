package controller

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildPasswordResetLinkEscapesQueryValues(t *testing.T) {
	link := buildPasswordResetLink("https://example.com", "user+tag&x@example.com", "123456")
	require.Equal(t,
		"https://example.com/user/reset?email=user%2Btag%26x%40example.com&token=123456",
		link)
}
