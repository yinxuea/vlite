package domain

import "strings"

// sensitiveMarkers 是「忽略疑似密码/密钥」的启发式关键词。
// 不做正则或内容猜测，宁可漏过也不要误伤正常代码或文档，只拦常见显式标记。
var sensitiveMarkers = []string{
	"密码", "口令", "密钥", "私钥", "访问令牌",
	"password", "passwd", "pwd=", "secret", "token=", "access_token",
	"api_key", "apikey", "private key", "client_secret", "bearer ",
	"-----begin ",
}

// IsSensitive 判断文本是否带明显的密码/密钥标记（大小写无关）。
func IsSensitive(text string) bool {
	if text == "" {
		return false
	}
	low := strings.ToLower(text)
	for _, marker := range sensitiveMarkers {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}
