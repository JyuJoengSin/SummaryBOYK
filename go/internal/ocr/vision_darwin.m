//go:build darwin && cgo

// Objective-C 桥接：用系统 Vision 框架识别图片文字，结果以 JSON 返回给 Go。
// 编译由 cgo 负责（vision_darwin.m 文件名限制只在 macOS 构建）。

#import <Foundation/Foundation.h>
#import <Vision/Vision.h>
#import <ImageIO/ImageIO.h>
#import <CoreGraphics/CoreGraphics.h>
#include <stdlib.h>

static char *sbk_json_error(NSString *message) {
    NSDictionary *payload = @{@"error": message ?: @"Vision OCR failed"};
    NSData *data = [NSJSONSerialization dataWithJSONObject:payload options:0 error:nil];
    if (data == nil) {
        return strdup("{\"error\":\"Vision OCR failed\"}");
    }
    NSString *text = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
    return strdup(text.UTF8String);
}

char *sbk_vision_ocr(const void *bytes, size_t len, const char *langs, int fast) {
    @autoreleasepool {
        if (bytes == NULL || len == 0) {
            return sbk_json_error(@"image data is empty");
        }
        NSData *data = [NSData dataWithBytes:bytes length:len];
        CGImageSourceRef source = CGImageSourceCreateWithData((__bridge CFDataRef)data, NULL);
        if (source == NULL) {
            return sbk_json_error(@"unsupported image format");
        }
        CGImageRef image = CGImageSourceCreateImageAtIndex(source, 0, NULL);
        CFRelease(source);
        if (image == NULL) {
            return sbk_json_error(@"cannot decode image");
        }

        VNImageRequestHandler *handler = [[VNImageRequestHandler alloc] initWithCGImage:image options:@{}];
        VNRecognizeTextRequest *request = [[VNRecognizeTextRequest alloc] init];
        request.recognitionLevel = fast ? VNRequestTextRecognitionLevelFast : VNRequestTextRecognitionLevelAccurate;
        request.usesLanguageCorrection = YES;
        if (langs != NULL && strlen(langs) > 0) {
            NSMutableArray<NSString *> *list = [NSMutableArray array];
            NSString *raw = [NSString stringWithUTF8String:langs];
            for (NSString *item in [raw componentsSeparatedByString:@","]) {
                NSString *trimmed = [item stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
                if (trimmed.length > 0) {
                    [list addObject:trimmed];
                }
            }
            if (list.count > 0) {
                request.recognitionLanguages = list;
            }
        }

        NSError *error = nil;
        BOOL ok = [handler performRequests:@[request] error:&error];
        CGImageRelease(image);
        if (!ok) {
            return sbk_json_error(error.localizedDescription ?: @"Vision request failed");
        }

        NSMutableArray *lines = [NSMutableArray array];
        for (VNRecognizedTextObservation *observation in request.results) {
            VNRecognizedText *best = [[observation topCandidates:1] firstObject];
            if (best == nil || best.string.length == 0) {
                continue;
            }
            [lines addObject:@{
                @"text": best.string,
                @"confidence": @((double)best.confidence),
            }];
        }
        NSDictionary *payload = @{@"lines": lines};
        NSData *json = [NSJSONSerialization dataWithJSONObject:payload options:0 error:nil];
        if (json == nil) {
            return sbk_json_error(@"cannot encode OCR result");
        }
        NSString *text = [[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];
        return strdup(text.UTF8String);
    }
}

void sbk_vision_free(char *s) {
    free(s);
}
