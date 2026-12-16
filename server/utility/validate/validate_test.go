// Package validate_test
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package validate_test

import (
	"github.com/gogf/gf/v2/test/gtest"
	"hotgo/utility/validate"
	"testing"
)

func TestIsEmail(t *testing.T) {
	b := validate.IsEmail("QTT123456@163.com")
	gtest.Assert(true, b)
}

func TestIsChineseMobile(t *testing.T) {
	for _, mobile := range []string{"13000000000", "13800138000", "19912345678"} {
		if !validate.IsChineseMobile(mobile) {
			t.Fatalf("valid mainland mobile %q rejected", mobile)
		}
	}
	for _, mobile := range []string{"", "123", "12800138000", "1380013800", "138001380000", "+8613800138000", "abc"} {
		if validate.IsChineseMobile(mobile) {
			t.Fatalf("invalid mainland mobile %q accepted", mobile)
		}
	}
}
