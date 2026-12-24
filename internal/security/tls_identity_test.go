package security

import (
	"bytes"
	"errors"
	"testing"

	"yourdesk/internal/deviceid"
)

// 容器等環境沒有硬體識別，仍須能建立憑證；私鑰由隨機值決定，不同裝置不得相同，重新啟動須沿用。
func TestServerTLSIdentityWithoutHardwareID(t *testing.T) {
	original := currentIdentity
	t.Cleanup(func() { currentIdentity = original })
	currentIdentity = func() (deviceid.Identity, error) {
		return deviceid.Identity{}, errors.New("沒有硬體識別")
	}
	first := t.TempDir()
	created, err := ServerTLSIdentity(first, []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := ServerTLSIdentity(first, []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(created.Certificate[0], loaded.Certificate[0]) {
		t.Fatal("重新啟動後憑證改變")
	}
	other, err := ServerTLSIdentity(t.TempDir(), []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(created.Leaf.RawSubjectPublicKeyInfo, other.Leaf.RawSubjectPublicKeyInfo) {
		t.Fatal("不同裝置使用相同的金鑰")
	}
}
