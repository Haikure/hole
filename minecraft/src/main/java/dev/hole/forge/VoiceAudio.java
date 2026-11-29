package dev.hole.forge;

import com.google.gson.JsonObject;
import javax.sound.sampled.*;
import java.util.*;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.ArrayBlockingQueue;

/** Audio devices only; codecs, pacing and network authorization belong to core. */
public interface VoiceAudio extends AutoCloseable {
    void capture(boolean enabled) throws Exception;
    byte[] read() throws Exception;
    void write(byte[] pcm) throws Exception;
    default String route(){return "";}
    void close();
    static VoiceAudio open(CoreClient core,String input,String output) throws Exception {return NativeCore.android()?new Android(core,input,output):new Desktop(input,output);}
    static VoiceDevices devices(CoreClient core)throws Exception {
        if(!NativeCore.android())return Desktop.devices();
        JsonObject request=new JsonObject();request.addProperty("op","devices");
        JsonObject result=core.invoke("android_audio",request);
        if(result.has("error"))throw new IllegalStateException(result.get("error").getAsString());
        return VoiceDevices.fromJson(result);
    }

    final class Android implements VoiceAudio {
        private final CoreClient core;
        private final String inputDevice,outputDevice;
        private String route="";
        Android(CoreClient core,String input,String output)throws Exception {this.core=core;inputDevice=input;outputDevice=output;call("start",null,false);}
        private JsonObject call(String op,byte[] pcm,boolean enabled)throws Exception {
            JsonObject input=new JsonObject();input.addProperty("op",op);input.addProperty("enabled",enabled);
            if(op.equals("start")){input.addProperty("input",inputDevice);input.addProperty("output",outputDevice);}
            if(pcm!=null)input.addProperty("pcm",Base64.getEncoder().encodeToString(pcm));
            JsonObject out=core.invoke("android_audio",input);
            if(out.has("error"))throw new IllegalStateException(out.get("error").getAsString());return out;
        }
        public void capture(boolean enabled)throws Exception {call("capture",null,enabled);}
        public byte[] read()throws Exception {JsonObject r=call("read",null,false);route=r.has("route")?r.get("route").getAsString():"";return Base64.getDecoder().decode(r.get("pcm").getAsString());}
        public String route(){return route;}
        public void write(byte[] pcm)throws Exception {call("write",pcm,false);}
        public void close(){try{call("stop",null,false);}catch(Exception ignored){}}
    }
    final class Desktop implements VoiceAudio {
        private static final AudioFormat FORMAT=new AudioFormat(48000f,16,1,true,false);
        private final String inputDevice;
        private final ArrayBlockingQueue<byte[]> input=new ArrayBlockingQueue<>(4),output=new ArrayBlockingQueue<>(4);
        private volatile boolean active=true;
        private volatile TargetDataLine microphone;
        private final SourceDataLine speaker;
        private volatile String error;
        static String id(Mixer.Info info){
            String text=new com.google.gson.Gson().toJson(List.of(info.getName(),info.getVendor(),info.getDescription(),info.getVersion()));
            return "java:"+Base64.getUrlEncoder().withoutPadding().encodeToString(text.getBytes(StandardCharsets.UTF_8));
        }
        private static DataLine.Info lineInfo(boolean input){return new DataLine.Info(input?TargetDataLine.class:SourceDataLine.class,FORMAT);}
        static VoiceDevices devices(){return new VoiceDevices(devices(true),devices(false));}
        private static List<VoiceDevices.Device> devices(boolean input){
            List<VoiceDevices.Device> result=new ArrayList<>();result.add(VoiceDevices.DEFAULT);
            for(Mixer.Info info:AudioSystem.getMixerInfo())if(AudioSystem.getMixer(info).isLineSupported(lineInfo(input)))
                result.add(new VoiceDevices.Device(id(info),info.getName()));
            return result;
        }
        private static Line line(String id,boolean input)throws Exception {
            if(id.isEmpty())return AudioSystem.getLine(lineInfo(input));
            Mixer selected=null;
            for(Mixer.Info info:AudioSystem.getMixerInfo())if(id(info).equals(id) && AudioSystem.getMixer(info).isLineSupported(lineInfo(input))){
                if(selected!=null)throw new IllegalStateException("存在同名音频设备，请使用系统默认");
                selected=AudioSystem.getMixer(info);
            }
            if(selected==null)throw new IllegalStateException((input?"输入":"输出")+"设备不可用，请重新选择");
            return selected.getLine(lineInfo(input));
        }
        Desktop(String inputId,String outputId)throws Exception {
            inputDevice=inputId;
            speaker=(SourceDataLine)line(outputId,false);
            try{speaker.open(FORMAT,7680);speaker.start();}catch(Exception e){speaker.close();throw e;}
            thread("playback",()->{while(active){byte[] pcm=output.poll(100,java.util.concurrent.TimeUnit.MILLISECONDS);if(pcm!=null){int n=0;while(active && n<pcm.length){int wrote=speaker.write(pcm,n,pcm.length-n);if(wrote<=0)throw new IllegalStateException("扬声器停止");n+=wrote;}}}});
        }
        private interface Work {void run()throws Exception;}
        private void thread(String name,Work work){thread(name,work,()->active);}
        private void thread(String name,Work work,java.util.function.BooleanSupplier current){Thread t=new Thread(()->{try{work.run();}catch(Exception e){if(current.getAsBoolean())error="音频设备错误："+e.getMessage();}},"Hole voice "+name);t.setDaemon(true);t.start();}
        public synchronized void capture(boolean enabled)throws Exception {
            if(!enabled){TargetDataLine old=microphone;microphone=null;if(old!=null)old.close();input.clear();return;}
            if(microphone!=null)return;
            TargetDataLine line=(TargetDataLine)line(inputDevice,true);
            try{line.open(FORMAT,7680);line.start();}catch(Exception e){line.close();throw e;}
            microphone=line;
            thread("capture",()->{while(active && microphone==line){byte[] pcm=new byte[1920];int n=0;while(active && microphone==line && n<pcm.length){int count=line.read(pcm,n,pcm.length-n);if(count<=0)break;n+=count;}if(microphone!=line)break;if(n!=pcm.length)throw new IllegalStateException("麦克风停止");if(!input.offer(pcm)){input.poll();input.offer(pcm);}}},()->active && microphone==line);
        }
        public byte[] read(){if(error!=null)throw new IllegalStateException(error);byte[] pcm=input.poll();return pcm==null?new byte[0]:pcm;}
        public void write(byte[] pcm){if(error!=null)throw new IllegalStateException(error);if(!output.offer(pcm)){output.poll();output.offer(pcm);}}
        public void close(){active=false;try{capture(false);}catch(Exception ignored){}speaker.close();output.clear();}
    }
}
