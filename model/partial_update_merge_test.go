package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 前端把更新字段声明为 optional，只提交 name 时 DB.Save 会把 type/items/
// description 写成零值。Update 必须只覆盖显式给出的字段。
func TestPrefillGroupPartialUpdateKeepsUnsubmittedColumns(t *testing.T) {
	previous := DB
	DB = openTestDB(t, &PrefillGroup{})
	t.Cleanup(func() { DB = previous })

	seed := PrefillGroup{
		Name:        "models",
		Type:        "model",
		Items:       JSONValue(`["gpt-4"]`),
		Description: "kept",
		CreatedTime: 1700000000,
	}
	require.NoError(t, seed.Insert())
	created := seed.CreatedTime

	partial := PrefillGroup{Id: seed.Id, Name: "renamed"}
	require.NoError(t, partial.Update())

	var got PrefillGroup
	require.NoError(t, DB.First(&got, seed.Id).Error)
	require.Equal(t, "renamed", got.Name)
	require.Equal(t, "model", got.Type, "未提交的 type 不得被零值覆盖")
	require.JSONEq(t, `["gpt-4"]`, string(got.Items), "未提交的 items 不得被清空")
	require.Equal(t, "kept", got.Description)
	require.Equal(t, created, got.CreatedTime, "未提交的 created_time 不得被归零")

	// 显式给出的字段仍要生效。
	full := PrefillGroup{Id: seed.Id, Type: "vendor", Description: "changed"}
	require.NoError(t, full.Update())
	require.NoError(t, DB.First(&got, seed.Id).Error)
	require.Equal(t, "renamed", got.Name, "未提交的 name 保持原值")
	require.Equal(t, "vendor", got.Type)
	require.Equal(t, "changed", got.Description)
}

func TestVendorPartialUpdateKeepsUnsubmittedColumns(t *testing.T) {
	previous := DB
	DB = openTestDB(t, &Vendor{})
	t.Cleanup(func() { DB = previous })

	seed := Vendor{Name: "openai", Description: "kept", Icon: "icon.png", Status: 1}
	require.NoError(t, seed.Insert())

	partial := Vendor{Id: seed.Id, Name: "openai-renamed"}
	require.NoError(t, partial.Update())

	var got Vendor
	require.NoError(t, DB.First(&got, seed.Id).Error)
	require.Equal(t, "openai-renamed", got.Name)
	require.Equal(t, "kept", got.Description)
	require.Equal(t, "icon.png", got.Icon)
	require.Equal(t, 1, got.Status, "未提交的 status 不得被零值覆盖")
}
