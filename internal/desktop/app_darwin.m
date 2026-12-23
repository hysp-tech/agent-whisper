//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#include <stdlib.h>
#include <string.h>

char *chooseProjectFolder(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        [NSApp activateIgnoringOtherApps:YES];
        NSOpenPanel *panel = [NSOpenPanel openPanel];
        panel.canChooseFiles = NO;
        panel.canChooseDirectories = YES;
        panel.allowsMultipleSelection = NO;
        panel.canCreateDirectories = NO;
        panel.message = @"Choose a Whisper project folder";
        panel.prompt = @"Open";
        if ([panel runModal] != NSModalResponseOK || panel.URL.path.length == 0) {
            return NULL;
        }
        return strdup(panel.URL.path.UTF8String);
    }
}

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

void showAppAlert(const char *message) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        [NSApp activateIgnoringOtherApps:YES];
        NSAlert *alert = [[NSAlert alloc] init];
        alert.messageText = @"Agent Whisper";
        alert.informativeText = [NSString stringWithUTF8String:message ? message : ""];
        [alert addButtonWithTitle:@"OK"];
        [alert runModal];
    }
}
