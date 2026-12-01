#import "CTDBRepairDecoder.h"
#import "CTDBXLD.h"

@implementation CTDBRepairJob {
@public
	int *_positions;
	unsigned short *_magnitudes;
	int _count;
	int _applied;
	long long _frames;
}

- (instancetype)initWithPositions:(const int *)positions magnitudes:(const unsigned short *)magnitudes count:(int)count
{
	self = [super init];
	if(!self) return nil;
	_count = count;
	_positions = malloc(sizeof(int) * (count ? count : 1));
	_magnitudes = malloc(sizeof(unsigned short) * (count ? count : 1));
	memcpy(_positions, positions, sizeof(int) * count);
	memcpy(_magnitudes, magnitudes, sizeof(unsigned short) * count);
	return self;
}

- (void)dealloc
{
	free(_positions);
	free(_magnitudes);
}

- (int)count { return _count; }
- (int)applied { @synchronized(self) { return _applied; } }
- (long long)frames { @synchronized(self) { return _frames; } }

@end

static NSMutableDictionary *gJobs = nil; /* path -> CTDBRepairJob */

@implementation XLDCTDBRepairDecoder {
	id <CTDBXLDDecoderMethods> _inner;
	CTDBRepairJob *_job;
	long long _position; /* next frame the inner decoder will deliver */
	int _next;           /* index of the first correction at or after _position */
	BOOL _failed;
}

+ (void)registerJob:(CTDBRepairJob *)job forPath:(NSString *)path
{
	@synchronized([XLDCTDBRepairDecoder class]) {
		if(!gJobs) gJobs = [[NSMutableDictionary alloc] init];
		[gJobs setObject:job forKey:path];
	}
}

+ (void)unregisterPath:(NSString *)path
{
	@synchronized([XLDCTDBRepairDecoder class]) {
		[gJobs removeObjectForKey:path];
	}
}

/* XLD only asks these of bundle principal classes, which this is not. */
+ (BOOL)canHandleFile:(char *)path { return NO; }
+ (BOOL)canLoadThisBundle { return YES; }

- (void)seekCorrectionsTo:(long long)frame
{
	/* First correction whose word position is at or after frame * 2. */
	long long word = frame * 2;
	int lo = 0, hi = _job->_count;
	while(lo < hi) {
		int mid = lo + (hi - lo) / 2;
		if(_job->_positions[mid] < word) lo = mid + 1;
		else hi = mid;
	}
	_next = lo;
}

- (BOOL)openFile:(char *)path
{
	NSString *file = [NSString stringWithUTF8String:path];
	@synchronized([XLDCTDBRepairDecoder class]) {
		_job = [gJobs objectForKey:file];
	}
	if(!_job) return NO;
	_inner = [CTDBXLDDecoderCenter() preferredDecoderForFile:file];
	if(!_inner || ![_inner openFile:path]) return NO;
	if([_inner channels] != 2 || [_inner isFloat]) return NO;
	_position = 0;
	_next = 0;
	return YES;
}

- (int)decodeToBuffer:(int *)buffer frames:(int)count
{
	int got = [_inner decodeToBuffer:buffer frames:count];
	if(got <= 0) return got;

	/* XLD buffers hold 32-bit samples with the audio in the high 16 bits. */
	long long firstWord = _position * 2;
	long long endWord = (_position + got) * 2;
	while(_next < _job->_count && _job->_positions[_next] < endWord) {
		long long word = _job->_positions[_next];
		if(word < firstWord) {
			_failed = YES; /* cannot happen: positions ascend and seeks reposition */
			break;
		}
		unsigned int sample = (unsigned int)buffer[word - firstWord];
		unsigned int fixed = ((sample >> 16) ^ _job->_magnitudes[_next]) & 0xFFFF;
		buffer[word - firstWord] = (int)((fixed << 16) | (sample & 0xFFFF));
		_next++;
	}
	_position += got;
	@synchronized(_job) {
		if(_next > _job->_applied) _job->_applied = _next;
		if(_position > _job->_frames) _job->_frames = _position;
	}
	return got;
}

- (int64_t)seekToFrame:(int64_t)frame
{
	int64_t result = [_inner seekToFrame:frame];
	_position = result;
	[self seekCorrectionsTo:result];
	return result;
}

- (BOOL)error
{
	return _failed || [_inner error];
}

/* The repaired audio is 16-bit, whatever the source file's container says. */
- (int)bytesPerSample
{
	return 2;
}

- (void)closeFile
{
	[_inner closeFile];
}

/* Everything else (format, length, metadata, cue sheet...) is the source file's own. */
- (id)forwardingTargetForSelector:(SEL)selector
{
	return _inner;
}

- (BOOL)respondsToSelector:(SEL)selector
{
	return [super respondsToSelector:selector] || [(id)_inner respondsToSelector:selector];
}

@end
