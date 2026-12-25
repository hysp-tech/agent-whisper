//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#include <stdlib.h>
#include <string.h>

void setDockIcon(const void *bytes, int length) {
    if (bytes == NULL || length <= 0) {
        return;
    }
    @autoreleasepool {
        [NSApplication sharedApplication];
        NSData *data = [NSData dataWithBytes:bytes length:(NSUInteger)length];
        NSImage *image = [[NSImage alloc] initWithData:data];
        if (image != nil) {
            NSApp.applicationIconImage = image;
        }
    }
}
