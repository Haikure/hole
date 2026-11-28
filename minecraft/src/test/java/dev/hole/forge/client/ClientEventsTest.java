package dev.hole.forge.client;

import net.minecraft.client.gui.screens.GenericDirtMessageScreen;
import net.minecraft.client.gui.screens.PauseScreen;
import net.minecraft.client.gui.screens.Screen;
import net.minecraft.client.gui.screens.TitleScreen;
import net.minecraft.client.gui.screens.multiplayer.JoinMultiplayerScreen;
import net.minecraft.client.gui.screens.multiplayer.SafetyScreen;
import net.minecraft.network.chat.Component;
import net.minecraftforge.client.event.ClientPlayerNetworkEvent;
import net.minecraftforge.client.event.ScreenEvent;
import org.junit.Test;
import static org.junit.Assert.*;

public class ClientEventsTest {
    @Test public void preConnectCleanupWithNoPlayerDoesNotEnterTheRuntime() {
        // Forge fires this before every ConnectScreen connection. There is no
        // mod runtime in this JVM test; entering it would initialize HoleMod.
        ClientEvents.disconnected(new ClientPlayerNetworkEvent.LoggingOut(null,null,null));
    }

    @Test public void multiplayerLobbyReturnsToHomeInsteadOfTheTransitionScreen() throws Exception {
        Screen home=new TitleScreen();
        assertLobbyParent(home,home);
        assertLobbyParent(home,new SafetyScreen(home));
        assertLobbyParent(home,new GenericDirtMessageScreen(Component.empty()));
        assertLobbyParent(home,null);
    }

    @Test public void multiplayerLobbyPreservesCustomReturnTargets() throws Exception {
        Screen customMenu=new Screen(Component.literal("Custom menu")) {};
        assertLobbyParent(customMenu,new GenericDirtMessageScreen(Component.empty()));
        assertLobbyParent(null,new GenericDirtMessageScreen(Component.empty()));
    }

    @Test public void vanillaListRemainsAccessibleWhenReturningFromItsChildScreens() {
        LobbyScreen lobby=new LobbyScreen(new TitleScreen());
        JoinMultiplayerScreen list=new JoinMultiplayerScreen(lobby);
        for(Screen current:new Screen[]{lobby,new GenericDirtMessageScreen(Component.empty()),list}) {
            ScreenEvent.Opening event=new ScreenEvent.Opening(current,list);
            ClientEvents.opening(event);
            assertSame(list,event.getNewScreen());
        }
        // Refresh creates a new list with the same parent.
        JoinMultiplayerScreen refreshed=new JoinMultiplayerScreen(lobby);
        ScreenEvent.Opening event=new ScreenEvent.Opening(list,refreshed);
        ClientEvents.opening(event);
        assertSame(refreshed,event.getNewScreen());
    }

    @Test public void pauseMenuLobbyKeepsItsReturnTarget() throws Exception {
        Screen pause=new PauseScreen(true);
        LobbyScreen lobby=new LobbyScreen(pause);
        ScreenEvent.Opening event=new ScreenEvent.Opening(pause,lobby);
        ClientEvents.opening(event);
        assertSame(lobby,event.getNewScreen());
        assertSame(pause,parentOf(lobby));
    }

    private static void assertLobbyParent(Screen expected,Screen current) throws Exception {
        ScreenEvent.Opening event=new ScreenEvent.Opening(current,new JoinMultiplayerScreen(expected));
        ClientEvents.opening(event);
        assertTrue(event.getNewScreen() instanceof LobbyScreen);
        assertSame(expected,parentOf((LobbyScreen)event.getNewScreen()));
    }

    private static Screen parentOf(LobbyScreen lobby) throws Exception {
        var field=LobbyScreen.class.getDeclaredField("parent");
        field.setAccessible(true);
        return (Screen)field.get(lobby);
    }
}
