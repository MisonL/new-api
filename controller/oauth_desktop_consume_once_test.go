package controller

import (
	"bytes"
	"net/http/httptest"
	"sync"
	"testing"
)

// 桌面端 handoff 的领取必须是一次性的。并发的 poll 会先都读到同一份
// completed 快照，但只有一个能真正消费；抢输的必须停止，否则同一次浏览器
// 确认能换出多个会话（未开 2FA 时等于一次确认多个可用会话）。这里用一个
// 让两个请求都读完快照再放行的 store 把该交错固定下来。
type desktopOAuthRaceStore struct {
	*memoryDesktopOAuthStore
	mu     sync.Mutex
	reads  int
	second chan struct{}
}

func (s *desktopOAuthRaceStore) GetByHandoff(handoffToken string) (*desktopOAuthRequest, bool, error) {
	request, found, err := s.memoryDesktopOAuthStore.GetByHandoff(handoffToken)
	s.mu.Lock()
	s.reads++
	n := s.reads
	s.mu.Unlock()
	switch {
	case n == 1:
		// 等第二个 poll 也读完快照，两个请求才同时进入消费阶段。
		<-s.second
	case n == 2:
		select {
		case <-s.second:
		default:
			close(s.second)
		}
	}
	return request, found, err
}

func TestDesktopHandoffPollClaimsSessionOnlyOnceUnderConcurrentPolls(t *testing.T) {
	setupTwoFAGateTestDB(t)

	user := createUserForBindTest(t, "handoff-race-user")
	request, err := createDesktopOAuthRequest("handoff-race", desktopOAuthModeLogin, 0, 0, "")
	if err != nil {
		t.Fatalf("failed to create desktop oauth request: %v", err)
	}
	base := newMemoryDesktopOAuthStore()
	if err := base.Create(request); err != nil {
		t.Fatalf("failed to seed desktop oauth request: %v", err)
	}
	if err := base.Complete(request.State, user.Id); err != nil {
		t.Fatalf("failed to complete desktop oauth request: %v", err)
	}
	resetDesktopOAuthStoreForTest(&desktopOAuthRaceStore{memoryDesktopOAuthStore: base, second: make(chan struct{})})
	t.Cleanup(func() { resetDesktopOAuthStoreForTest(nil) })

	router := newTwoFAGateDesktopRouter()
	server := httptest.NewServer(router)
	defer server.Close()

	pollResults := make([]twoFAGateResponse, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	for i := 0; i < 2; i++ {
		go func(idx int) {
			defer wg.Done()
			client := newTestHTTPClient(t)
			resp, err := client.Get(server.URL + "/api/oauth/desktop/poll?handoff_token=" + request.HandoffToken)
			if err != nil {
				t.Errorf("poll %d failed: %v", idx, err)
				return
			}
			defer resp.Body.Close()
			var raw bytes.Buffer
			if _, err := raw.ReadFrom(resp.Body); err != nil {
				t.Errorf("poll %d read failed: %v", idx, err)
				return
			}
			pollResults[idx] = decodeTwoFAGateResponse(t, raw.Bytes())
		}(i)
	}
	wg.Wait()

	issued := 0
	for _, result := range pollResults {
		if result.Success {
			issued++
		}
	}
	if issued != 1 {
		t.Fatalf("expected exactly one poll to claim a session, got %d: %+v", issued, pollResults)
	}
}

// desktopOAuthLostConsumeStore 模拟并发 poll：读取快照时记录还在，真正消费时
// 已被另一个 poll 领走（found=false）。处理器不能拿旧快照继续签发会话。
type desktopOAuthLostConsumeStore struct {
	*memoryDesktopOAuthStore
}

func (s *desktopOAuthLostConsumeStore) Consume(handoffToken string) (*desktopOAuthRequest, bool, error) {
	return nil, false, nil
}

func TestDesktopHandoffPollStopsWhenAnotherPollConsumedTheRequest(t *testing.T) {
	setupTwoFAGateTestDB(t)

	user := createUserForBindTest(t, "handoff-lost-consume-user")
	request, err := createDesktopOAuthRequest("handoff-lost-consume", desktopOAuthModeLogin, 0, 0, "")
	if err != nil {
		t.Fatalf("failed to create desktop oauth request: %v", err)
	}
	base := newMemoryDesktopOAuthStore()
	if err := base.Create(request); err != nil {
		t.Fatalf("failed to seed desktop oauth request: %v", err)
	}
	if err := base.Complete(request.State, user.Id); err != nil {
		t.Fatalf("failed to complete desktop oauth request: %v", err)
	}
	resetDesktopOAuthStoreForTest(&desktopOAuthLostConsumeStore{memoryDesktopOAuthStore: base})
	t.Cleanup(func() { resetDesktopOAuthStoreForTest(nil) })

	router := newTwoFAGateDesktopRouter()
	server := httptest.NewServer(router)
	defer server.Close()
	client := newTestHTTPClient(t)

	resp, err := client.Get(server.URL + "/api/oauth/desktop/poll?handoff_token=" + request.HandoffToken)
	if err != nil {
		t.Fatalf("failed to poll desktop oauth: %v", err)
	}
	defer resp.Body.Close()
	var raw bytes.Buffer
	if _, err := raw.ReadFrom(resp.Body); err != nil {
		t.Fatalf("failed to read poll response: %v", err)
	}
	polled := decodeTwoFAGateResponse(t, raw.Bytes())
	if polled.Success {
		t.Fatalf("expected poll to stop when the request was already consumed, got %s", string(raw.Bytes()))
	}
}
