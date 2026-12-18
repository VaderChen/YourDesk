//go:build darwin && cgo

#import <AppKit/AppKit.h>

void ydUseAccessoryWindow(void) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        if (app.activationPolicy != NSApplicationActivationPolicyAccessory) {
            [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
        }
    }
}
