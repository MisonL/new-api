package common

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

var testFetchPolicy = FetchSSRFPolicy{
	DomainFilterMode:       false,
	IpFilterMode:           false,
	AllowedPorts:           []string{"80", "443", "8080", "8443"},
	ApplyIPFilterForDomain: true,
}

func TestValidateURLForFetchRejectsPrivateIPByDefault(t *testing.T) {
	_, err := ValidateURLForFetch(context.Background(), "http://127.0.0.1:8080/x", false, testFetchPolicy)
	require.Error(t, err)
	require.Contains(t, err.Error(), "private IP address not allowed")
}

func TestValidateURLForFetchAllowsPrivateIPWhenExplicitlyAllowed(t *testing.T) {
	ips, err := ValidateURLForFetch(context.Background(), "http://127.0.0.1:8080/x", true, testFetchPolicy)
	require.NoError(t, err)
	require.NotEmpty(t, ips)
	require.Equal(t, net.ParseIP("127.0.0.1").String(), ips[0].String())
}

func TestValidateURLForFetchRejectsUnsupportedScheme(t *testing.T) {
	for _, raw := range []string{"ftp://example.com/x", "file:///etc/passwd"} {
		_, err := ValidateURLForFetch(context.Background(), raw, true, testFetchPolicy)
		require.Error(t, err, raw)
		require.Contains(t, err.Error(), "unsupported protocol")
	}
}

func TestValidateURLForFetchRejectsPortOutsideWhitelist(t *testing.T) {
	_, err := ValidateURLForFetch(context.Background(), "http://203.0.113.10:9001/x", true, testFetchPolicy)
	require.Error(t, err)
	require.Contains(t, err.Error(), "port 9001 is not allowed")
}

// fetch 的私网决定必须独立于全局开关与全局 AllowPrivateIp：这里没有触碰
// DefaultSSRFProtection，策略全部来自参数，全局值怎么改都不影响结果。
func TestValidateURLForFetchIsIndependentOfGlobalProtection(t *testing.T) {
	previous := DefaultSSRFProtection
	t.Cleanup(func() { DefaultSSRFProtection = previous })
	DefaultSSRFProtection.AllowPrivateIp = true

	_, err := ValidateURLForFetch(context.Background(), "http://127.0.0.1:8080/x", false, testFetchPolicy)
	require.Error(t, err, "allowPrivate=false 时不得被全局 AllowPrivateIp=true 连带放宽")
}

func TestValidateURLForFetchResolvesDomainAndRejectsPrivateResult(t *testing.T) {
	previousLookup := lookupIPForSSRF
	t.Cleanup(func() { lookupIPForSSRF = previousLookup })
	lookupIPForSSRF = func(_ context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("10.0.0.5")}, nil
	}

	_, err := ValidateURLForFetch(context.Background(), "http://internal.example/x", false, testFetchPolicy)
	require.Error(t, err)
	require.Contains(t, err.Error(), "private IP address not allowed")
	require.Contains(t, err.Error(), "internal.example")
}

func TestValidateURLForFetchReturnsResolvedIPsForPinning(t *testing.T) {
	previousLookup := lookupIPForSSRF
	t.Cleanup(func() { lookupIPForSSRF = previousLookup })
	lookupIPForSSRF = func(_ context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("203.0.113.7"), net.ParseIP("203.0.113.8")}, nil
	}

	// 203.0.0.0/24 属 TEST-NET-3，被私网判定拦截；本用例只验证"解析结果
	// 原样返回供 transport pin"，因此显式允许私网。
	ips, err := ValidateURLForFetch(context.Background(), "http://public.example/x", true, testFetchPolicy)
	require.NoError(t, err)
	require.Len(t, ips, 2)
}

func TestFetchSSRFContextMarkerRoundTrip(t *testing.T) {
	allowPrivate, marked := FetchSSRFAllowPrivate(context.Background())
	require.False(t, marked)

	allowPrivate, marked = FetchSSRFAllowPrivate(WithFetchSSRFValidation(context.Background(), true))
	require.True(t, marked)
	require.True(t, allowPrivate)

	allowPrivate, marked = FetchSSRFAllowPrivate(WithFetchSSRFValidation(context.Background(), false))
	require.True(t, marked, "false 是显式决定，必须与未标记区分")
	require.False(t, allowPrivate)
}
