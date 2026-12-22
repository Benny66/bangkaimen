//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
#import <stdlib.h>
#import <string.h>

// bangSetDockBadge 在 AppKit 主线程更新程序坞角标；label 为空时清除角标。
// 这里先把 C 字符串复制一份再进主队列，避免调用方栈上缓冲在异步执行前失效。
static void bangSetDockBadge(const char *label) {
	char *copy = NULL;
	if (label != NULL && label[0] != '\0') {
		copy = strdup(label);
	}
	dispatch_async(dispatch_get_main_queue(), ^{
		NSApplication *app = [NSApplication sharedApplication];
		if (app != nil) {
			NSDockTile *tile = [app dockTile];
			if (copy == NULL) {
				[tile setBadgeLabel:nil];
			} else {
				NSString *value = [NSString stringWithUTF8String:copy];
				[tile setBadgeLabel:value];
			}
			[tile display];
		}
		free(copy);
	});
}
*/
import "C"

import "unsafe"

// setDockBadgeLabel 更新 macOS 程序坞角标（红点/数字）；空串表示清除。
func setDockBadgeLabel(label string) {
	if label == "" {
		C.bangSetDockBadge(nil)
		return
	}
	cLabel := C.CString(label)
	defer C.free(unsafe.Pointer(cLabel))
	C.bangSetDockBadge(cLabel)
}
