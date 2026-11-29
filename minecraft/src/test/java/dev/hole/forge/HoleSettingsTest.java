package dev.hole.forge;

import java.nio.file.*;
import org.junit.Test;
import static org.junit.Assert.*;

public class HoleSettingsTest {
    @Test public void audioPreferencesRoundTripAndOldConfigurationsKeepSystemDefaults()throws Exception {
        Path directory=Files.createTempDirectory("hole-audio-config"),path=directory.resolve("hole.json");
        try{
            Files.writeString(path,"{}");HoleSettings settings=HoleSettings.load(path);
            assertEquals("",settings.voiceInputDevice);assertEquals("",settings.voiceOutputDevice);
            settings.voiceInputDevice="java:microphone";settings.voiceOutputDevice="android:headphones";
            settings.copy().save(path);HoleSettings loaded=HoleSettings.load(path);
            assertEquals(settings.deviceId,loaded.deviceId);assertEquals(settings.voiceInputDevice,loaded.voiceInputDevice);assertEquals(settings.voiceOutputDevice,loaded.voiceOutputDevice);
            Files.writeString(path,"{\"voiceInputDevice\":null}");
            try{HoleSettings.load(path);fail("accepted null device");}catch(java.io.IOException expected){}
        }finally{Files.deleteIfExists(path);Files.delete(directory);}
    }
    @Test public void keepsIdentityAndRejectsCorruptConfiguration() throws Exception {
        Path directory=Files.createTempDirectory("hole-config-test"),path=directory.resolve("hole.json");
        try {
            HoleSettings first=HoleSettings.load(path);
            assertEquals(first.deviceId,HoleSettings.load(path).deviceId);
            Files.writeString(path,"{\"password\":null}");
            try {HoleSettings.load(path);fail("accepted null secret");}catch(java.io.IOException expected){}
            assertEquals("{\"password\":null}",Files.readString(path));
        } finally {Files.deleteIfExists(path);Files.delete(directory);}
    }
}
