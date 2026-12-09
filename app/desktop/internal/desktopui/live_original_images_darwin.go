//go:build darwin && cgo

//nolint:gocritic // dupImport reports cgo's generated unsafe imports as duplicates.
package desktopui

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework ImageIO -framework CoreGraphics
#import <Foundation/Foundation.h>
#import <ImageIO/ImageIO.h>
#include <errno.h>
#include <unistd.h>

static size_t readPreviewBytes(void *info, void *buffer, off_t offset, size_t count) {
    const int fd = *(const int *)info;
    ssize_t n;
    do {
        n = pread(fd, buffer, count, offset);
    } while (n < 0 && errno == EINTR);
    return n > 0 ? (size_t)n : 0;
}

static CFDataRef encodePreviewPNG(CGImageRef thumbnail, int maxEdge) {
    if (CGImageGetWidth(thumbnail) > (size_t)maxEdge || CGImageGetHeight(thumbnail) > (size_t)maxEdge) {
        return NULL;
    }
    CFMutableDataRef png = CFDataCreateMutable(NULL, 0);
    if (!png) {
        return NULL;
    }
    CGImageDestinationRef destination = CGImageDestinationCreateWithData(png, CFSTR("public.png"), 1, NULL);
    if (!destination) {
        CFRelease(png);
        return NULL;
    }
    CGImageDestinationAddImage(destination, thumbnail, NULL);
    bool written = CGImageDestinationFinalize(destination);
    CFRelease(destination);
    if (!written) {
        CFRelease(png);
        return NULL;
    }
    return png;
}

static const void *previewPNGData(CFDataRef png) {
    return CFDataGetBytePtr(png);
}

// The provider may seek within the original without reading it into a Go slice.
static CFDataRef renderImageThumbnail(int fd, off_t size, bool tiff, int maxEdge,
                                     int maxDimension, int maxPixels, int *width, int *height) {
    @autoreleasepool {
        CGDataProviderDirectCallbacks callbacks = {0, NULL, NULL, readPreviewBytes, NULL};
        CGDataProviderRef provider = CGDataProviderCreateDirect(&fd, size, &callbacks);
        if (!provider) {
            return NULL;
        }
        NSDictionary *sourceOptions = @{(__bridge NSString *)kCGImageSourceShouldCache: @NO};
        CGImageSourceRef source = CGImageSourceCreateWithDataProvider(provider, (__bridge CFDictionaryRef)sourceOptions);
        CGDataProviderRelease(provider);
        if (!source) {
            return NULL;
        }
        CFStringRef expectedType = tiff ? CFSTR("public.tiff") : CFSTR("public.jpeg");
        CFStringRef actualType = CGImageSourceGetType(source);
        if (!actualType || !CFEqual(actualType, expectedType)) {
            CFRelease(source);
            return NULL;
        }
        NSDictionary *props = CFBridgingRelease(CGImageSourceCopyPropertiesAtIndex(source, 0, NULL));
        NSInteger w = [props[(__bridge NSString *)kCGImagePropertyPixelWidth] integerValue];
        NSInteger h = [props[(__bridge NSString *)kCGImagePropertyPixelHeight] integerValue];
        if (w <= 0 || w > maxDimension || h <= 0 || h > maxDimension || w > maxPixels / h) {
            CFRelease(source);
            return NULL;
        }
        NSDictionary *options = @{
            (__bridge NSString *)kCGImageSourceCreateThumbnailFromImageAlways: @YES,
            (__bridge NSString *)kCGImageSourceCreateThumbnailWithTransform: @YES,
            (__bridge NSString *)kCGImageSourceThumbnailMaxPixelSize: @(maxEdge),
            (__bridge NSString *)kCGImageSourceShouldCacheImmediately: @YES,
        };
        CGImageRef thumbnail = CGImageSourceCreateThumbnailAtIndex(source, 0, (__bridge CFDictionaryRef)options);
        CFDataRef result = NULL;
        if (thumbnail) {
            result = encodePreviewPNG(thumbnail, maxEdge);
            CGImageRelease(thumbnail);
            NSInteger orientation = [props[(__bridge NSString *)kCGImagePropertyOrientation] integerValue];
            bool swap = orientation >= 5 && orientation <= 8;
            *width = (int)(swap ? h : w);
            *height = (int)(swap ? w : h);
        }
        CFRelease(source);
        return result;
    }
}
*/
import "C"

import (
	"context"
	"errors"
	"image"
	"os"
	"runtime"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagepreview"
)

func renderOriginalImagePreview(ctx context.Context, source *os.File, size int64, mediaType string, maxEdge int) ([]byte, image.Point, error) {
	if mediaType != clip.JPEG && mediaType != clip.TIFF {
		return renderGoImagePreview(ctx, source, mediaType, maxEdge)
	}
	// The native provider only needs the open descriptor. Drop the name before
	// calling the decoder so an interrupted decode cannot leave the original.
	unlinkErr := os.Remove(source.Name())
	if unlinkErr != nil {
		return nil, image.Point{}, unlinkErr
	}
	var width, height C.int
	data := C.renderImageThumbnail(C.int(source.Fd()), C.off_t(size), C.bool(mediaType == clip.TIFF), C.int(maxEdge),
		C.int(imagepreview.MaxDimension), C.int(imagepreview.MaxPixels), &width, &height)
	runtime.KeepAlive(source)
	if data == 0 {
		return nil, image.Point{}, errors.New("could not decode image preview")
	}
	defer C.CFRelease(C.CFTypeRef(data))
	if err := ctx.Err(); err != nil {
		return nil, image.Point{}, err
	}
	length := C.CFDataGetLength(data)
	if length <= 0 || length > 8<<20 {
		return nil, image.Point{}, errors.New("invalid image preview length")
	}
	raw := C.GoBytes(C.previewPNGData(data), C.int(length))
	return raw, image.Pt(int(width), int(height)), nil
}
