//go:build darwin

package main

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdlib.h>
#include <string.h>
#include <Security/Security.h>

// 读一条通用密码；没有时返回 NULL。返回值由调用方 free。
static char *kc_get(const char *service, const char *account) {
    CFStringRef svc = CFStringCreateWithCString(NULL, service, kCFStringEncodingUTF8);
    CFStringRef acc = CFStringCreateWithCString(NULL, account, kCFStringEncodingUTF8);
    CFMutableDictionaryRef q = CFDictionaryCreateMutable(NULL, 0,
        &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
    CFDictionarySetValue(q, kSecAttrService, svc);
    CFDictionarySetValue(q, kSecAttrAccount, acc);
    CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
    CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);

    CFTypeRef data = NULL;
    OSStatus st = SecItemCopyMatching(q, &data);
    char *out = NULL;
    if (st == errSecSuccess && data && CFGetTypeID(data) == CFDataGetTypeID()) {
        CFIndex n = CFDataGetLength((CFDataRef)data);
        out = (char *)malloc((size_t)n + 1);
        if (out) {
            memcpy(out, CFDataGetBytePtr((CFDataRef)data), (size_t)n);
            out[n] = 0;
        }
    }
    if (data) CFRelease(data);
    CFRelease(q);
    CFRelease(svc);
    CFRelease(acc);
    return out;
}
*/
import "C"

import "unsafe"

// keychainGet 读钥匙串里的 Key。写入用：
//
//	security add-generic-password -s cn.iyunci.lingobubble -a <profile 名> -w
func keychainGet(service, account string) string {
	cs, ca := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	p := C.kc_get(cs, ca)
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}
