#import "CTDBDecoderGlue.h"
#import "CTDBXLD.h"
#import "libctdbbridge.h"

#define READ_CHUNK 8192

@interface CTDBOpenDecoder : NSObject {
@public
	id <CTDBXLDDecoderMethods> decoder;
	int *buffer;
}
@end

@implementation CTDBOpenDecoder
- (void)dealloc
{
	free(buffer);
}
@end

static id <CTDBXLDDecoderCenterMethods> gDecoderCenter = nil;
static NSMutableDictionary *gInfoCache = nil; /* path -> NSArray of numbers */

static id <CTDBXLDDecoderMethods> OpenDecoder(const char *path)
{
	NSString *file = [[NSFileManager defaultManager] stringWithFileSystemRepresentation:path length:strlen(path)];
	id <CTDBXLDDecoderMethods> decoder = [gDecoderCenter preferredDecoderForFile:file];
	if(!decoder) return nil;
	if(![decoder openFile:(char *)path]) {
		[decoder closeFile];
		return nil;
	}
	return decoder;
}

/* Width actually used by the first two seconds of audio: 16 when the low 16
   bits of every sample are zero, 24 when the low 8 are, else 32. This is the
   same test the command line tool applies to ffmpeg's 32-bit output, so that
   16-bit audio stored in a 24-bit file is accepted as CD audio. */
static int EffectiveBits(id <CTDBXLDDecoderMethods> decoder)
{
	int channels = [decoder channels];
	long long remaining = 2LL * [decoder samplerate];
	int *buffer = malloc(READ_CHUNK * channels * sizeof(int));
	unsigned int mask = 0;
	while(remaining > 0) {
		int want = remaining > READ_CHUNK ? READ_CHUNK : (int)remaining;
		int got = [decoder decodeToBuffer:buffer frames:want];
		if(got <= 0 || [decoder error]) break;
		for(int i = 0; i < got * channels; i++) mask |= (unsigned int)buffer[i];
		remaining -= got;
	}
	free(buffer);
	if((mask & 0xFFFF) == 0) return 16;
	if((mask & 0xFF) == 0) return 24;
	return 32;
}

static int GlueInfo(const char *path, int *sampleRate, int *bitsPerSample, int *effectiveBits, int *channels, long long *frames)
{
	@autoreleasepool {
		NSString *key = [NSString stringWithUTF8String:path];
		NSArray *cached = nil;
		@synchronized(gInfoCache) {
			cached = [gInfoCache objectForKey:key];
		}
		if(!cached) {
			id <CTDBXLDDecoderMethods> decoder = OpenDecoder(path);
			if(!decoder) return -1;
			/* The core only handles integer PCM; report float as too wide for CD audio. */
			int bits = [decoder isFloat] ? 32 : [decoder bytesPerSample] * 8;
			int rate = [decoder samplerate];
			int ch = [decoder channels];
			long long total = [decoder totalFrames];
			int effective = bits;
			if(bits > 16 && ![decoder isFloat] && ch > 0) effective = EffectiveBits(decoder);
			cached = @[@(rate), @(bits), @(ch), @(total), @(effective)];
			[decoder closeFile];
			@synchronized(gInfoCache) {
				[gInfoCache setObject:cached forKey:key];
			}
		}
		*sampleRate = [[cached objectAtIndex:0] intValue];
		*bitsPerSample = [[cached objectAtIndex:1] intValue];
		*channels = [[cached objectAtIndex:2] intValue];
		*frames = [[cached objectAtIndex:3] longLongValue];
		*effectiveBits = [[cached objectAtIndex:4] intValue];
		return 0;
	}
}

static void *GlueOpen(const char *path)
{
	@autoreleasepool {
		id <CTDBXLDDecoderMethods> decoder = OpenDecoder(path);
		if(!decoder) return NULL;
		if([decoder channels] != 2 || [decoder isFloat]) {
			[decoder closeFile];
			return NULL;
		}
		CTDBOpenDecoder *open = [[CTDBOpenDecoder alloc] init];
		open->decoder = decoder;
		open->buffer = malloc(READ_CHUNK * 2 * sizeof(int));
		return (void *)CFBridgingRetain(open);
	}
}

static int GlueRead(void *handle, short *out, int frames)
{
	@autoreleasepool {
		CTDBOpenDecoder *open = (__bridge CTDBOpenDecoder *)handle;
		if(frames > READ_CHUNK) frames = READ_CHUNK;
		int got = [open->decoder decodeToBuffer:open->buffer frames:frames];
		if([open->decoder error]) return -1;
		if(got <= 0) return 0;
		/* XLD hands out 32-bit samples with the audio in the high bits. */
		for(int i = 0; i < got * 2; i++) out[i] = (short)(open->buffer[i] >> 16);
		return got;
	}
}

static void GlueClose(void *handle)
{
	@autoreleasepool {
		CTDBOpenDecoder *open = (CTDBOpenDecoder *)CFBridgingRelease(handle);
		[open->decoder closeFile];
	}
}

id CTDBXLDValue(id object, NSString *key)
{
	@try {
		return [object valueForKey:key];
	}
	@catch(NSException *e) {
		return nil;
	}
}

id <CTDBXLDDecoderCenterMethods> CTDBXLDDecoderCenter(void)
{
	return gDecoderCenter;
}

BOOL CTDBInstallXLDDecoders(void)
{
	id center = CTDBXLDValue([NSApp delegate], @"decoderCenter");
	if(![center respondsToSelector:@selector(preferredDecoderForFile:)]) return NO;

	gDecoderCenter = center;
	gInfoCache = [[NSMutableDictionary alloc] init];
	CTDBDecoder callbacks = { GlueInfo, GlueOpen, GlueRead, GlueClose };
	CTDBSetDecoder(&callbacks);
	return YES;
}

void CTDBResetDecoderCache(void)
{
	@synchronized(gInfoCache) {
		[gInfoCache removeAllObjects];
	}
}
