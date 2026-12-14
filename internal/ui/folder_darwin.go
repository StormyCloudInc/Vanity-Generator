//go:build darwin

package ui

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdlib.h>
#include <string.h>

// appWindow returns the app's window, to attach the dialog to.
static NSWindow *appWindow(void) {
	if (NSApp.mainWindow != nil) {
		return NSApp.mainWindow;
	}
	for (NSWindow *window in NSApp.windows) {
		if (window.isVisible && window.canBecomeMainWindow) {
			return window;
		}
	}
	return nil;
}

// chooseFolder shows the system's folder dialog, starting in start if that is
// not NULL, and waits until it is closed. It returns the chosen folder for the
// caller to free, or NULL when the dialog was cancelled. It must not be
// called on the main thread.
static char *chooseFolder(const char *title, const char *start) {
	__block char *chosen = NULL;
	dispatch_semaphore_t closed = dispatch_semaphore_create(0);

	// AppKit only runs on the main thread. The dialog is started there and
	// reports back when it is closed: waiting for it on the main thread
	// would hold up everything else that runs there.
	dispatch_async(dispatch_get_main_queue(), ^{
		NSOpenPanel *panel = [NSOpenPanel openPanel];
		panel.canChooseFiles = NO;
		panel.canChooseDirectories = YES;
		panel.canCreateDirectories = YES;
		panel.allowsMultipleSelection = NO;
		panel.message = [NSString stringWithUTF8String:title];
		panel.prompt = @"Choose";
		if (start != NULL) {
			panel.directoryURL = [NSURL fileURLWithPath:[NSString stringWithUTF8String:start] isDirectory:YES];
		}
		void (^finish)(NSModalResponse) = ^(NSModalResponse response) {
			if (response == NSModalResponseOK && panel.URL != nil) {
				chosen = strdup(panel.URL.fileSystemRepresentation);
			}
			dispatch_semaphore_signal(closed);
		};
		NSWindow *window = appWindow();
		if (window != nil) {
			[panel beginSheetModalForWindow:window completionHandler:finish];
		} else {
			[panel beginWithCompletionHandler:finish];
		}
	});
	dispatch_semaphore_wait(closed, DISPATCH_TIME_FOREVER);
	return chosen;
}
*/
import "C"

import "unsafe"

// chooseFolder asks for a folder with the system's dialog, starting in start.
// It returns "" when the dialog was cancelled.
func chooseFolder(title, start string) (string, error) {
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	var cStart *C.char
	if start != "" {
		cStart = C.CString(start)
		defer C.free(unsafe.Pointer(cStart))
	}
	chosen := C.chooseFolder(cTitle, cStart)
	if chosen == nil {
		return "", nil
	}
	defer C.free(unsafe.Pointer(chosen))
	return C.GoString(chosen), nil
}
