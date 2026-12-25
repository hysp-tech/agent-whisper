//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <Security/Security.h>
#include <string.h>

static NSMutableDictionary *envQuery(const char *account) {
    return [NSMutableDictionary dictionaryWithDictionary:@{
        (id)kSecClass: (id)kSecClassGenericPassword,
        (id)kSecAttrService: @"org.hysp.ghostplex.environments",
        (id)kSecAttrAccount: [NSString stringWithUTF8String:account],
        (id)kSecAttrSynchronizable: @NO
    }];
}

int envPut(const char *account, const char *value) {
    @autoreleasepool {
        NSMutableDictionary *query = envQuery(account);
        query[(id)kSecValueData] = [NSData dataWithBytes:value length:strlen(value)];
        return SecItemAdd((CFDictionaryRef)query, NULL);
    }
}

char *envGet(const char *account, int *status) {
    @autoreleasepool {
        NSMutableDictionary *query = envQuery(account);
        query[(id)kSecReturnData] = @YES;
        CFTypeRef data = NULL;
        *status = SecItemCopyMatching((CFDictionaryRef)query, &data);
        if (*status != errSecSuccess) return NULL;
        NSString *value = [[NSString alloc] initWithData:(NSData *)data encoding:NSUTF8StringEncoding];
        CFRelease(data);
        char *copy = value ? strdup(value.UTF8String) : NULL;
        [value release];
        return copy;
    }
}

int envRemove(const char *account) {
    @autoreleasepool {
        OSStatus status = SecItemDelete((CFDictionaryRef)envQuery(account));
        return status == errSecItemNotFound ? errSecSuccess : status;
    }
}
