package database

import (
	"testing"

	"PromAI/pkg/crypto"
)

// HuaweiCloudConfig 的 AK 与 SK 都必须加密落库，读出还原，
// 且对历史明文数据、重复保存保持兼容（幂等）。
func TestHuaweiCloudConfigAKSKEncryption(t *testing.T) {
	SetStoreKey("unit-test-store-key-0123456789")

	c := &HuaweiCloudConfig{
		AccessKey: "AKTEST0123456789",
		SecretKey: "SKTEST9876543210",
	}
	if err := c.BeforeSave(nil); err != nil {
		t.Fatalf("BeforeSave 失败: %v", err)
	}
	if !crypto.IsEncrypted(c.AccessKey) {
		t.Errorf("AccessKey 未加密落库: %q", c.AccessKey)
	}
	if !crypto.IsEncrypted(c.SecretKey) {
		t.Errorf("SecretKey 未加密落库: %q", c.SecretKey)
	}

	// 重复保存不应二次加密（否则解密会拿到密文而不是明文）
	ak1, sk1 := c.AccessKey, c.SecretKey
	if err := c.BeforeSave(nil); err != nil {
		t.Fatalf("重复 BeforeSave 失败: %v", err)
	}
	if c.AccessKey != ak1 || c.SecretKey != sk1 {
		t.Errorf("重复保存发生二次加密: ak %q -> %q, sk %q -> %q", ak1, c.AccessKey, sk1, c.SecretKey)
	}

	// 读出后必须还原成原始明文，签名逻辑才能正常工作
	if err := c.AfterFind(nil); err != nil {
		t.Fatalf("AfterFind 失败: %v", err)
	}
	if c.AccessKey != "AKTEST0123456789" || c.SecretKey != "SKTEST9876543210" {
		t.Errorf("解密结果不符: ak=%q sk=%q", c.AccessKey, c.SecretKey)
	}
}

// 存量数据里 AK/SK 是无 enc: 前缀的明文，AfterFind 必须原样返回（平滑升级）。
func TestHuaweiCloudConfigLegacyPlaintext(t *testing.T) {
	SetStoreKey("unit-test-store-key-0123456789")
	legacy := &HuaweiCloudConfig{AccessKey: "PLAINAK", SecretKey: "PLAINSK"}
	if err := legacy.AfterFind(nil); err != nil {
		t.Fatalf("AfterFind 失败: %v", err)
	}
	if legacy.AccessKey != "PLAINAK" || legacy.SecretKey != "PLAINSK" {
		t.Errorf("历史明文被误改: ak=%q sk=%q", legacy.AccessKey, legacy.SecretKey)
	}
	// 空值不应被加密成非空串
	empty := &HuaweiCloudConfig{}
	if err := empty.BeforeSave(nil); err != nil {
		t.Fatalf("BeforeSave 失败: %v", err)
	}
	if empty.AccessKey != "" || empty.SecretKey != "" {
		t.Errorf("空凭据不应被改写: ak=%q sk=%q", empty.AccessKey, empty.SecretKey)
	}
}
