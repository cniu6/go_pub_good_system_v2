package admin

import (
	"context"
	"testing"

	"github.com/gogf/gf/v2/encoding/gbase64"
	"hotgo/internal/consts"
	"hotgo/internal/model/input/adminin"
	"hotgo/utility/encrypt"
)

func encryptPwdForTest(t *testing.T, plain string) string {
	t.Helper()
	cipher, err := encrypt.AesECBEncrypt([]byte(plain), consts.RequestEncryptKey)
	if err != nil {
		t.Fatalf("加密测试密码失败: %v", err)
	}
	return string(gbase64.Encode(cipher))
}

func TestMemberUpdatePwdInpFilter(t *testing.T) {
	ctx := context.Background()

	t.Run("密文解密后按明文长度校验-16位密码密文超长仍通过", func(t *testing.T) {
		plainOld := "oldPass123"
		plainNew := "1234567890123456" // 16字节明文，base64密文44字符
		in := &adminin.MemberUpdatePwdInp{
			OldPassword: encryptPwdForTest(t, plainOld),
			NewPassword: encryptPwdForTest(t, plainNew),
		}
		if len(in.NewPassword) <= 16 {
			t.Fatalf("测试前提不成立，密文长度应大于16: %d", len(in.NewPassword))
		}
		if err := in.Filter(ctx); err != nil {
			t.Fatalf("16位明文加密后应通过长度校验，实际报错: %v", err)
		}
		if in.OldPassword != plainOld || in.NewPassword != plainNew {
			t.Fatalf("解密写回不符: old=%s new=%s", in.OldPassword, in.NewPassword)
		}
	})

	t.Run("合法明文密码通过", func(t *testing.T) {
		in := &adminin.MemberUpdatePwdInp{
			OldPassword: "oldPass123",
			NewPassword: "newPass123",
		}
		if err := in.Filter(ctx); err != nil {
			t.Fatalf("6~16位明文密码应通过，实际报错: %v", err)
		}
		if in.OldPassword != "oldPass123" || in.NewPassword != "newPass123" {
			t.Fatalf("明文回退后被意外修改: %+v", in)
		}
	})

	t.Run("密文解密后短密码被拒绝", func(t *testing.T) {
		in := &adminin.MemberUpdatePwdInp{
			OldPassword: encryptPwdForTest(t, "oldPass123"),
			NewPassword: encryptPwdForTest(t, "abc"),
		}
		if err := in.Filter(ctx); err == nil {
			t.Fatal("3位新密码应被拒绝")
		}
	})

	t.Run("明文短密码被拒绝", func(t *testing.T) {
		in := &adminin.MemberUpdatePwdInp{
			OldPassword: "oldPass123",
			NewPassword: "abc",
		}
		if err := in.Filter(ctx); err == nil {
			t.Fatal("3位明文新密码应被拒绝")
		}
	})
}

func TestMemberUpdatePwdReqPreFilterChain(t *testing.T) {
	// 模拟 PreFilter 中间件对嵌入 MemberUpdatePwdInp 的 UpdatePwdReq 调用一次 Filter
	in := &adminin.MemberUpdatePwdInp{
		OldPassword: encryptPwdForTest(t, "oldPass123"),
		NewPassword: encryptPwdForTest(t, "newPass123"),
	}
	if err := in.Filter(context.Background()); err != nil {
		t.Fatalf("Filter 执行失败: %v", err)
	}
	// PreFilter 完成后 controller 透传给 logic 的是明文，logic 不再重复调用 Filter，直接参与哈希比对
	if in.OldPassword != "oldPass123" || in.NewPassword != "newPass123" {
		t.Fatalf("一次 Filter 后应得到明文，实际 old=%s new=%s", in.OldPassword, in.NewPassword)
	}
}
