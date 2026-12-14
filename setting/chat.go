package setting

import (
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
)

// 出厂聊天客户端列表。只在包初始化时构造，之后不再改写。
var defaultChats = []map[string]string{
	//{
	//	"ChatGPT Next Web 官方示例": "https://app.nextchat.dev/#/?settings={\"key\":\"{key}\",\"url\":\"{address}\"}",
	//},
	{
		"Cherry Studio": "cherrystudio://providers/api-keys?v=1&data={cherryConfig}",
	},
	{
		"AionUI": "aionui://provider/add?v=1&data={aionuiConfig}",
	},
	{
		"流畅阅读": "fluentread",
	},
	{
		"CC Switch": "ccswitch",
	},
	{
		"Lobe Chat 官方示例": "https://chat-preview.lobehub.com/?settings={\"keyVaults\":{\"openai\":{\"apiKey\":\"{key}\",\"baseURL\":\"{address}/v1\"}}}",
	},
	{
		"AI as Workspace": "https://aiaw.app/set-provider?provider={\"type\":\"openai\",\"settings\":{\"apiKey\":\"{key}\",\"baseURL\":\"{address}/v1\",\"compatibility\":\"strict\"}}",
	},
	{
		"AMA 问天": "ama://set-api-key?server={address}&key={key}",
	},
	{
		"OpenCat": "opencat://team/join?domain={address}&token={key}",
	},
}

// Chats 在 /api/status 等请求路径上被无锁读取，管理端保存设置会整体替换
// 切片；直接赋值与并发读取构成数据竞争（切片头三字撕裂读）。写方解析出
// 新切片后原子发布，读者只 Load 当前指针；已发布的切片不再被改写。
// 快照只读，调用方不得修改返回切片。
var chats atomic.Pointer[[]map[string]string]

func init() {
	chats.Store(&defaultChats)
}

// ChatsSnapshot 返回当前聊天客户端列表快照，只读。
func ChatsSnapshot() []map[string]string {
	pointer := chats.Load()
	if pointer == nil {
		return nil
	}
	return *pointer
}

// UpdateChatsByJsonString replaces the chat client list with a parsed payload.
//
// Decoding happens into a fresh slice first: the previous clear-then-decode
// order emptied the list even when the payload was rejected.
func UpdateChatsByJsonString(jsonString string) error {
	loaded := make([]map[string]string, 0)
	if err := common.Unmarshal([]byte(jsonString), &loaded); err != nil {
		return err
	}
	chats.Store(&loaded)
	return nil
}

func Chats2JsonString() string {
	jsonBytes, err := common.Marshal(ChatsSnapshot())
	if err != nil {
		common.SysLog("error marshalling chats: " + err.Error())
		return "[]"
	}
	return string(jsonBytes)
}
