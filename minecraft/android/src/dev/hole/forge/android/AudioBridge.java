package dev.hole.forge.android;

import android.Manifest;
import android.content.Context;
import android.content.pm.PackageManager;
import android.media.*;
import android.media.audiofx.AcousticEchoCanceler;
import android.media.audiofx.NoiseSuppressor;
import android.util.Base64;
import org.json.JSONObject;
import org.json.JSONArray;
import android.os.Build;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.ArrayBlockingQueue;
import java.util.concurrent.TimeUnit;

/** Runs exclusively in ART. Bounded queues keep the game/native calls nonblocking. */
public final class AudioBridge {
    private final Context context;
    private final AudioManager manager;
    private String inputDevice="",outputDevice="";
    private AudioDeviceInfo inputChoice,outputChoice;
    private long inputStarted,outputStarted;
    private ArrayBlockingQueue<byte[]> input=new ArrayBlockingQueue<>(4),output=new ArrayBlockingQueue<>(4);
    private volatile AudioRecord recorder;
    private volatile AudioTrack player;
    private volatile String error="";
    private AcousticEchoCanceler aec;
    private NoiseSuppressor noise;
    public AudioBridge(Context context){this.context=context;manager=(AudioManager)context.getSystemService(Context.AUDIO_SERVICE);}
    public synchronized String call(String text)throws Exception {
        JSONObject in=new JSONObject(text);String op=in.getString("op");
        try{
            if(op.equals("devices"))return new JSONObject().put("inputs",devices(true)).put("outputs",devices(false)).toString();
            if(op.equals("stop")){stop();return "{}";}
            if(op.equals("start")){stop();error="";inputDevice=in.optString("input","");outputDevice=in.optString("output","");start();return "{}";}
            if(!error.isEmpty())return new JSONObject().put("error",error).toString();
            if(op.equals("capture"))capture(in.getBoolean("enabled"));
            if(op.equals("read")){
                checkRoute(recorder,inputChoice,true,inputStarted);checkRoute(player,outputChoice,false,outputStarted);
                boolean inputReady=true;
                if(recorder!=null && inputChoice!=null){
                    AudioDeviceInfo actual=recorder.getRoutedDevice();
                    inputReady=actual!=null && actual.getId()==inputChoice.getId();
                    if(!inputReady)input.clear();
                }
                byte[] pcm=inputReady?input.poll():null;return new JSONObject().put("pcm",pcm==null?"":Base64.encodeToString(pcm,Base64.NO_WRAP))
                    .put("route","输入："+route(recorder)+" · 输出："+route(player)).toString();
            }
            if(op.equals("write")){byte[] pcm=Base64.decode(in.getString("pcm"),Base64.NO_WRAP);if(pcm.length!=1920)throw new IllegalArgumentException("PCM frame size");if(!output.offer(pcm)){output.poll();output.offer(pcm);}}
            return "{}";
        }catch(Exception e){if(op.equals("start") || op.equals("capture"))try{stop();}catch(Exception ignored){}return new JSONObject().put("error",e.getMessage()==null?"Android 音频不可用":e.getMessage()).toString();}
    }
    private AudioDeviceInfo[] available(boolean input){return manager.getDevices(input?AudioManager.GET_DEVICES_INPUTS:AudioManager.GET_DEVICES_OUTPUTS);}
    private String id(AudioDeviceInfo device){
        // Android port IDs change after reconnecting. Prefer type/name/address across sessions.
        String address=Build.VERSION.SDK_INT>=28?device.getAddress():"";
        String key=new JSONArray().put(device.getType()).put(device.getProductName().toString()).put(address).toString();
        return "android:"+Base64.encodeToString(key.getBytes(StandardCharsets.UTF_8),Base64.URL_SAFE|Base64.NO_WRAP|Base64.NO_PADDING);
    }
    private String name(AudioDeviceInfo device){
        String type=switch(device.getType()){
            case AudioDeviceInfo.TYPE_BUILTIN_MIC->"内置麦克风";
            case AudioDeviceInfo.TYPE_BUILTIN_SPEAKER->"扬声器";
            case AudioDeviceInfo.TYPE_BUILTIN_EARPIECE->"听筒";
            case AudioDeviceInfo.TYPE_WIRED_HEADSET->"有线耳麦";
            case AudioDeviceInfo.TYPE_WIRED_HEADPHONES->"有线耳机";
            case AudioDeviceInfo.TYPE_BLUETOOTH_SCO->"蓝牙通话";
            case AudioDeviceInfo.TYPE_BLUETOOTH_A2DP->"蓝牙播放";
            case AudioDeviceInfo.TYPE_USB_DEVICE,AudioDeviceInfo.TYPE_USB_HEADSET,AudioDeviceInfo.TYPE_USB_ACCESSORY->"USB 音频";
            case AudioDeviceInfo.TYPE_BLE_HEADSET,AudioDeviceInfo.TYPE_BLE_SPEAKER->"蓝牙 LE 音频";
            default->"音频设备 "+device.getType();
        };
        return type+" · "+device.getProductName();
    }
    private JSONArray devices(boolean input)throws Exception {
        JSONArray result=new JSONArray();
        for(AudioDeviceInfo device:available(input))result.put(new JSONObject().put("id",id(device)).put("name",name(device)));
        return result;
    }
    private AudioDeviceInfo find(String selected,boolean input){
        if(selected.isEmpty())return null;
        AudioDeviceInfo found=null;
        for(AudioDeviceInfo device:available(input))if(id(device).equals(selected)){
            if(found!=null)throw new IllegalStateException("无法区分同名音频设备，请使用系统默认");
            found=device;
        }
        if(found==null)throw new IllegalStateException((input?"输入":"输出")+"设备已断开，请重新选择");
        return found;
    }
    private String route(AudioRouting audio){
        if(audio==null)return "未开启";
        AudioDeviceInfo device=audio.getRoutedDevice();return device==null?"等待音频路由":name(device);
    }
    private static int routedId(AudioRouting audio){
        AudioDeviceInfo device=audio.getRoutedDevice();return device==null?-1:device.getId();
    }
    private void checkRoute(AudioRouting audio,AudioDeviceInfo expected,boolean input,long started){
        if(audio==null || expected==null || android.os.SystemClock.elapsedRealtime()-started<2000)return;
        AudioDeviceInfo actual=audio.getRoutedDevice();
        if(actual!=null && actual.getId()!=expected.getId())throw new IllegalStateException("安卓未采用所选"+(input?"输入":"输出")+"设备，请选择系统默认或其他设备");
    }
    private void start(){
        outputChoice=find(outputDevice,false);
        // Each stream owns its queue, so a retiring thread cannot consume a new stream's frames.
        ArrayBlockingQueue<byte[]> playback=new ArrayBlockingQueue<>(4);output=playback;
        int size=Math.max(7680,AudioTrack.getMinBufferSize(48000,AudioFormat.CHANNEL_OUT_MONO,AudioFormat.ENCODING_PCM_16BIT));
        AudioTrack track=new AudioTrack.Builder().setAudioAttributes(new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_GAME).setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build()).setAudioFormat(new AudioFormat.Builder().setSampleRate(48000).setChannelMask(AudioFormat.CHANNEL_OUT_MONO).setEncoding(AudioFormat.ENCODING_PCM_16BIT).build()).setBufferSizeInBytes(size).setTransferMode(AudioTrack.MODE_STREAM).build();
        if(track.getState()!=AudioTrack.STATE_INITIALIZED){track.release();throw new IllegalStateException("扬声器初始化失败");}
        player=track;
        if(!track.setPreferredDevice(outputChoice))throw new IllegalStateException("安卓拒绝所选输出设备");
        track.play();outputStarted=android.os.SystemClock.elapsedRealtime();
        Thread t=new Thread(()->{try{while(player==track){byte[] pcm=playback.poll(100,TimeUnit.MILLISECONDS);if(pcm!=null){int n=0;while(player==track && n<pcm.length){int count=track.write(pcm,n,pcm.length-n,AudioTrack.WRITE_BLOCKING);if(count<=0)throw new IllegalStateException("扬声器写入失败");n+=count;}}}}catch(Exception e){if(player==track)error="Android 播放失败";}},"Hole Android playback");t.setDaemon(true);t.start();
    }
    private void capture(boolean enabled){
        if(!enabled){AudioRecord old=recorder;recorder=null;if(old!=null){try{old.stop();}catch(Exception ignored){}old.release();}if(aec!=null){aec.release();aec=null;}if(noise!=null){noise.release();noise=null;}input.clear();return;}
        if(recorder!=null)return;
        if(context.checkSelfPermission(Manifest.permission.RECORD_AUDIO)!=PackageManager.PERMISSION_GRANTED)throw new IllegalStateException("请在安卓设置中允许 FCL 使用麦克风，然后重试");
        inputChoice=find(inputDevice,true);
        ArrayBlockingQueue<byte[]> capture=new ArrayBlockingQueue<>(4);input=capture;
        int size=Math.max(7680,AudioRecord.getMinBufferSize(48000,AudioFormat.CHANNEL_IN_MONO,AudioFormat.ENCODING_PCM_16BIT));
        AudioRecord rec=new AudioRecord.Builder().setAudioSource(MediaRecorder.AudioSource.VOICE_COMMUNICATION).setAudioFormat(new AudioFormat.Builder().setSampleRate(48000).setEncoding(AudioFormat.ENCODING_PCM_16BIT).setChannelMask(AudioFormat.CHANNEL_IN_MONO).build()).setBufferSizeInBytes(size).build();
        if(rec.getState()!=AudioRecord.STATE_INITIALIZED){rec.release();throw new IllegalStateException("麦克风初始化失败");}
        recorder=rec;
        if(!rec.setPreferredDevice(inputChoice))throw new IllegalStateException("安卓拒绝所选输入设备");
        try{if(AcousticEchoCanceler.isAvailable()){aec=AcousticEchoCanceler.create(rec.getAudioSessionId());if(aec!=null)aec.setEnabled(true);}if(NoiseSuppressor.isAvailable()){noise=NoiseSuppressor.create(rec.getAudioSessionId());if(noise!=null)noise.setEnabled(true);}}catch(Exception ignored){}
        rec.startRecording();inputStarted=android.os.SystemClock.elapsedRealtime();
        CaptureRoute route=inputChoice==null?null:new CaptureRoute(inputChoice.getId());
        Thread t=new Thread(()->{
            try{
                while(recorder==rec){
                    byte[] pcm=new byte[1920];int n=0;
                    if(route!=null)route.begin(routedId(rec));
                    while(recorder==rec && n<pcm.length){
                        if(route!=null)route.observe(routedId(rec));
                        int count=rec.read(pcm,n,pcm.length-n,AudioRecord.READ_BLOCKING);
                        if(count<=0)throw new IllegalStateException("麦克风读取失败");
                        if(route!=null)route.observe(routedId(rec));
                        n+=count;
                    }
                    if(recorder!=rec)break;
                    if(route!=null && !route.accept(pcm.length,rec.getBufferSizeInFrames()*2)){
                        capture.clear();continue;
                    }
                    if(!capture.offer(pcm)){capture.poll();capture.offer(pcm);}
                }
            }catch(Exception e){if(recorder==rec)error="Android 采集失败";}
        },"Hole Android capture");t.setDaemon(true);t.start();
    }
    private void stop(){capture(false);AudioTrack old=player;player=null;if(old!=null){try{old.stop();}catch(Exception ignored){}old.release();}input.clear();output.clear();}
}
