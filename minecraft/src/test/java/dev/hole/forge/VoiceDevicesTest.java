package dev.hole.forge;

import com.google.gson.*;
import javax.sound.sampled.Mixer;
import java.util.List;
import org.junit.Test;
import static org.junit.Assert.*;

public class VoiceDevicesTest {
    @Test public void ambiguousDevicesCannotTrapSelectionOrHideOtherDevices(){
        var duplicate=new VoiceDevices.Device("duplicate","同名音频设备");
        var first=new VoiceDevices.Device("first","USB 音频");
        var second=new VoiceDevices.Device("second","内置音频");
        VoiceDevices devices=new VoiceDevices(
            List.of(VoiceDevices.DEFAULT,duplicate,duplicate,first,second),
            List.of(VoiceDevices.DEFAULT,first,duplicate,second,duplicate));
        for(var choices:List.of(devices.inputs(),devices.outputs())){
            assertEquals("first",VoiceDevices.next(choices,""));
            assertEquals("second",VoiceDevices.next(choices,"first"));
            assertEquals("",VoiceDevices.next(choices,"second"));
            assertEquals("",VoiceDevices.next(choices,"duplicate"));
            assertTrue(VoiceDevices.name(choices,"duplicate").contains("不可用"));
        }
    }
    @Test public void androidDeviceListSeparatesDirectionsAndRecoversMissingChoice(){
        VoiceDevices devices=VoiceDevices.fromJson(JsonParser.parseString("{\"inputs\":[{\"id\":\"mic\",\"name\":\"USB 麦克风\"}],\"outputs\":[{\"id\":\"speaker\",\"name\":\"扬声器\"}]}").getAsJsonObject());
        assertEquals("",devices.inputs().get(0).id());assertEquals("",devices.outputs().get(0).id());
        assertEquals("mic",VoiceDevices.next(devices.inputs(),""));assertEquals("",VoiceDevices.next(devices.inputs(),"mic"));
        assertEquals("",VoiceDevices.next(devices.inputs(),"unplugged"));
        assertEquals("USB 麦克风",VoiceDevices.name(devices.inputs(),"mic"));assertTrue(VoiceDevices.name(devices.inputs(),"speaker").contains("不可用"));
    }
    @Test public void desktopIdentityUsesMetadataInsteadOfEnumerationPosition(){
        class Info extends Mixer.Info {Info(String name,String vendor){super(name,vendor,"USB audio","1");}}
        assertEquals(VoiceAudio.Desktop.id(new Info("mic","one")),VoiceAudio.Desktop.id(new Info("mic","one")));
        assertNotEquals(VoiceAudio.Desktop.id(new Info("mic","one")),VoiceAudio.Desktop.id(new Info("mic","two")));
    }
    @Test public void androidBridgePassesSelectionAndReportsActualRouteAndFailures()throws Exception {
        class Core implements CoreClient {
            JsonObject last;boolean failed;
            public JsonObject invoke(String op,JsonObject input){
                assertEquals("android_audio",op);last=input.deepCopy();
                if(failed)return JsonParser.parseString("{\"error\":\"设备已断开\"}").getAsJsonObject();
                return JsonParser.parseString("{\"pcm\":\"\",\"route\":\"输入：未开启 · 输出：有线耳机\"}").getAsJsonObject();
            }
            public void close(){}
        }
        Core core=new Core();
        try(VoiceAudio.Android audio=new VoiceAudio.Android(core,"android:mic","android:headphones")){
            assertEquals("start",core.last.get("op").getAsString());assertFalse(core.last.get("enabled").getAsBoolean());
            assertEquals("android:mic",core.last.get("input").getAsString());assertEquals("android:headphones",core.last.get("output").getAsString());
            assertEquals(0,audio.read().length);assertTrue(audio.route().contains("有线耳机"));
            audio.capture(true);assertTrue(core.last.get("enabled").getAsBoolean());
            core.failed=true;try{audio.read();fail("ignored device error");}catch(IllegalStateException expected){assertEquals("设备已断开",expected.getMessage());}
        }
        assertEquals("stop",core.last.get("op").getAsString());
    }
}
