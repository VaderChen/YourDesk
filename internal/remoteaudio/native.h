#ifndef YD_AUDIO_NATIVE_H
#define YD_AUDIO_NATIVE_H
#ifdef __cplusplus
extern "C" {
#endif
void *yd_audio_open(int mode,int codec,int bitrate,int preference,int *hardware,char *error,int length);
int yd_audio_process(void *handle,const void *input,int length,void *output,int capacity);
// 播放裝置中尚未播出的取樣框數；無法得知時為 -1。
int yd_audio_queued(void *handle);
void yd_audio_close(void *handle);
#ifdef __cplusplus
}
#endif
#endif
