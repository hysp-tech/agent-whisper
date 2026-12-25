//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import "_cgo_export.h"

static NSString *const debugKey = @"GhostPlexDebugFailedChats";

@interface GhostPlexWindow : NSObject <WKScriptMessageHandlerWithReply, WKNavigationDelegate, NSWindowDelegate, NSApplicationDelegate>
@property uintptr_t session;
@property(assign) WKWebView *dashboard;
@property(retain) dispatch_queue_t requests;
@end

@implementation GhostPlexWindow
- (void)toggleChatDebug:(NSMenuItem *)sender {
    BOOL enabled = sender.state != NSControlStateValueOn;
    sender.state = enabled ? NSControlStateValueOn : NSControlStateValueOff;
    [NSUserDefaults.standardUserDefaults setBool:enabled forKey:debugKey];
    dispatch_async(self.requests, ^{
        dashboardDebug(self.session, enabled);
        dispatch_async(dispatch_get_main_queue(), ^{
            [self.dashboard evaluateJavaScript:@"window.dispatchEvent(new Event('chat-debug-changed'))" completionHandler:nil];
        });
    });
}

// The page supplies bytes and a suggested name, never a destination. Export
// the original source, not the sandboxed preview or the surrounding chat.
- (void)saveArtifact:(WKScriptMessage *)message reply:(void (^)(id, NSString *))reply {
    NSDictionary *item = message.body;
    NSString *name = item[@"name"], *source = item[@"source"];
    if (![name isKindOfClass:NSString.class] || name.length > 100 ||
        ![name isEqualToString:name.lastPathComponent] || ![source isKindOfClass:NSString.class] || source.length > 131072) {
        reply(nil, @"Invalid artifact");
        return;
    }
    NSData *data = [item[@"encoding"] isEqual:@"base64"]
        ? [[[NSData alloc] initWithBase64EncodedString:source options:0] autorelease]
        : [source dataUsingEncoding:NSUTF8StringEncoding];
    if (!data) { reply(nil, @"Invalid image data"); return; }
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.nameFieldStringValue = name;
    panel.message = @"Save the original artifact. Scripts and external content blocked in preview may run if opened elsewhere.";
    [panel beginSheetModalForWindow:message.webView.window completionHandler:^(NSModalResponse result) {
        if (result != NSModalResponseOK) { reply(@NO, nil); return; }
        NSError *error = nil;
        if (![data writeToURL:panel.URL options:NSDataWritingAtomic error:&error]) {
            reply(nil, error.localizedDescription);
        } else {
            reply(@YES, nil);
        }
    }];
}
- (void)webView:(WKWebView *)view decidePolicyForNavigationAction:(WKNavigationAction *)action
 decisionHandler:(void (^)(WKNavigationActionPolicy))decide {
    // In-memory dashboard and sandboxed inline previews only. No links,
    // redirects, file URLs or new windows. The bridge stays main-frame only.
    NSString *url = action.request.URL.absoluteString;
    BOOL local = action.targetFrame && (action.targetFrame.mainFrame
        ? [url isEqualToString:@"about:blank"] : [url isEqualToString:@"about:srcdoc"]);
    decide(local ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message
            replyHandler:(void (^)(id, NSString *))reply {
    if (message.frameInfo.mainFrame && [message.name isEqualToString:@"chooseFolder"]) {
        NSOpenPanel *panel = [NSOpenPanel openPanel];
        panel.canChooseFiles = NO;
        panel.canChooseDirectories = YES;
        panel.allowsMultipleSelection = NO;
        panel.message = @"Link a working folder or reopen an existing GhostPlex project";
        panel.prompt = @"Choose";
        [panel beginSheetModalForWindow:message.webView.window completionHandler:^(NSModalResponse result) {
            if (result != NSModalResponseOK) { reply(nil, nil); return; }
            NSString *path = panel.URL.path;
            dispatch_async(self.requests, ^{
                char *token = dashboardFolder(self.session, (char *)path.UTF8String);
                NSString *key = [NSString stringWithUTF8String:token];
                free(token);
                dispatch_async(dispatch_get_main_queue(), ^{ reply(@{@"path":path, @"token":key}, nil); });
            });
        }];
        return;
    }
    if (message.frameInfo.mainFrame && [message.name isEqualToString:@"saveArtifact"] &&
        [message.body isKindOfClass:NSDictionary.class]) {
        [self saveArtifact:message reply:reply];
        return;
    }
    if (!message.frameInfo.mainFrame || ![message.body isKindOfClass:NSString.class]) {
        reply(nil, @"Invalid dashboard request");
        return;
    }
    NSString *request = message.body;
    // A busy SQLite writer must not block window events. Keep request order.
    dispatch_async(self.requests, ^{
        @autoreleasepool {
            char *json = dashboardRequest(self.session, (char *)request.UTF8String);
            NSString *result = [NSString stringWithUTF8String:json];
            free(json);
            dispatch_async(dispatch_get_main_queue(), ^{ reply(result, nil); });
        }
    });
}

- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
    // Let Go cancel and reap any active CLI processes on Cmd-Q too.
    [sender.mainWindow close];
    return NSTerminateCancel;
}

- (void)windowWillClose:(NSNotification *)notification {
    [NSApp stop:nil];
    // Also wake nextEventMatchingMask: if the close came from a menu or a
    // callback rather than a mouse event. Otherwise the CLI can sit idle.
    [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
        location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0
        context:nil subtype:0 data1:0 data2:0] atStart:YES];
}
@end

// Command-line applications have no default Edit menu for WebKit shortcuts.
static NSMenu *submenu(NSMenu *bar, NSString *title) {
    NSMenuItem *item = [bar addItemWithTitle:title action:nil keyEquivalent:@""];
    item.submenu = [[NSMenu alloc] initWithTitle:title];
    return item.submenu;
}

void showDashboard(uintptr_t session, const char *html) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        NSImage *icon = NSApp.applicationIconImage;
        NSMenu *bar = [[NSMenu alloc] init];
        NSMenu *app = submenu(bar, @"GhostPlex");
        NSMenuItem *debug = [app addItemWithTitle:@"Debug Failed Chats" action:@selector(toggleChatDebug:) keyEquivalent:@""];
        debug.toolTip = @"Keep sanitized failure reports for new private chats in memory. Turn off to clear reports.";
        [app addItem:NSMenuItem.separatorItem];
        [app addItemWithTitle:@"Close Window" action:@selector(performClose:) keyEquivalent:@"w"];
        [app addItemWithTitle:@"Quit GhostPlex" action:@selector(terminate:) keyEquivalent:@"q"];
        NSMenu *edit = submenu(bar, @"Edit");
        [edit addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
        [edit addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
        [edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
        [edit addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
        [edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
        NSApp.mainMenu = bar;

        GhostPlexWindow *bridge = [[GhostPlexWindow alloc] init];
        NSApp.delegate = bridge;
        bridge.session = session;
        debug.target = bridge;
        BOOL enabled = [NSUserDefaults.standardUserDefaults boolForKey:debugKey];
        debug.state = enabled ? NSControlStateValueOn : NSControlStateValueOff;
        dashboardDebug(session, enabled);
        bridge.requests = dispatch_queue_create("ghostplex.dashboard", DISPATCH_QUEUE_SERIAL);
        WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
        config.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
        [config.userContentController addScriptMessageHandlerWithReply:bridge contentWorld:WKContentWorld.pageWorld name:@"ghostplex"];
        [config.userContentController addScriptMessageHandlerWithReply:bridge contentWorld:WKContentWorld.pageWorld name:@"saveArtifact"];
        [config.userContentController addScriptMessageHandlerWithReply:bridge contentWorld:WKContentWorld.pageWorld name:@"chooseFolder"];
        NSRect screen = NSScreen.mainScreen.visibleFrame;
        NSRect frame = NSMakeRect(0, 0, MIN(1240, screen.size.width - 44), MIN(810, screen.size.height - 72));
        NSWindow *window = [[NSWindow alloc] initWithContentRect:frame
            styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
            backing:NSBackingStoreBuffered defer:NO];
        window.title = @"GhostPlex";
        window.delegate = bridge;
        window.contentMinSize = NSMakeSize(780, 520);
        window.releasedWhenClosed = NO;
        WKWebView *view = [[WKWebView alloc] initWithFrame:frame configuration:config];
        bridge.dashboard = view;
        view.navigationDelegate = bridge;
        window.contentView = view;
        [view loadHTMLString:[NSString stringWithUTF8String:html] baseURL:nil];
        [window center];
        if (icon != nil) {
            NSApp.applicationIconImage = icon;
        }
        [window makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
        [NSApp run];
        dispatch_sync(bridge.requests, ^{});
    }
}
