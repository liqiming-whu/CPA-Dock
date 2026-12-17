package top.venuslee.cpadock;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

import android.app.Activity;
import android.app.ActivityManager;
import android.app.NotificationManager;
import android.app.Service;
import android.content.ActivityNotFoundException;
import android.content.ComponentName;
import android.content.Intent;
import android.net.Uri;
import android.os.PowerManager;
import android.provider.Settings;
import android.webkit.WebResourceRequest;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import java.util.Collections;
import java.util.Map;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.shadows.ShadowBuild;
import org.robolectric.util.ReflectionHelpers;

@RunWith(RobolectricTestRunner.class)
@Config(sdk = 35)
public class BackgroundTest {
    public static class PowerActivity extends Activity {
        public Intent last;
        public boolean reject;
        @Override public void startActivity(Intent target) {
            if (reject && !Settings.ACTION_APPLICATION_DETAILS_SETTINGS.equals(target.getAction())) {
                throw new ActivityNotFoundException();
            }
            last = target;
        }
    }

    @Test @Config(sdk = {26, 35}) public void requestIsUserDrivenAndStatusReflectsChanges() {
        PowerActivity a = Robolectric.buildActivity(PowerActivity.class).setup().get();
        BackgroundSettings screen = new BackgroundSettings(a);
        PowerManager pm = a.getSystemService(PowerManager.class);
        shadowOf(pm).setIgnoringBatteryOptimizations(a.getPackageName(), false);
        assertTrue(screen.summary().contains("锁屏"));
        assertNull(a.last);
        screen.open(0);
        assertEquals(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, a.last.getAction());
        assertEquals("package:" + a.getPackageName(), a.last.getDataString());
        shadowOf(pm).setIgnoringBatteryOptimizations(a.getPackageName(), true);
        assertTrue(screen.summary().contains("已免"));
        screen.open(0);
        assertEquals(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS, a.last.getAction());
        shadowOf(a.getSystemService(NotificationManager.class)).setNotificationsEnabled(false);
        assertTrue(screen.summary().contains("通知未开启"));
        screen.open(3);
        assertEquals(a.getPackageName(), a.last.getStringExtra(Settings.EXTRA_APP_PACKAGE));
    }

    @Test public void restrictedDeviceAndMissingVendorPage() {
        PowerActivity a = Robolectric.buildActivity(PowerActivity.class).setup().get();
        BackgroundSettings screen = new BackgroundSettings(a);
        shadowOf(a.getSystemService(ActivityManager.class)).setBackgroundRestricted(true);
        assertTrue(screen.summary().contains("后台受限"));
        ShadowBuild.setManufacturer("Xiaomi");
        screen.open(1);
        assertEquals("com.miui.powerkeeper", a.last.getComponent().getPackageName());
        assertEquals(a.getPackageName(), a.last.getStringExtra("package_name"));
        a.reject = true;
        for (int option = 0; option < 4; option++) {
            screen.open(option);
            assertEquals(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, a.last.getAction());
            assertEquals("package:" + a.getPackageName(), a.last.getDataString());
        }
    }

    @Test public void serviceRestartIsStickyButStopIsFinal() {
        DockService service = Robolectric.buildService(DockService.class).create().get();
        // Simulate the existing worker, never execute ARM64 binaries in a JVM test.
        ReflectionHelpers.setField(service, "started", true);
        assertEquals(Service.START_STICKY, service.onStartCommand(null, 0, 1));
        assertEquals(101, shadowOf(service).getLastForegroundNotificationId());
        assertEquals(Service.START_NOT_STICKY,
            service.onStartCommand(new Intent("top.venuslee.cpadock.STOP"), 0, 2));
        assertTrue((boolean) ReflectionHelpers.getField(service, "ending"));
        assertEquals(Service.START_NOT_STICKY, service.onStartCommand(null, 0, 3));
        service.onDestroy();
    }

    private WebResourceRequest click(String origin, boolean gesture) {
        return new WebResourceRequest() {
            public Uri getUrl() { return Uri.parse(origin + "/android/background"); }
            public boolean isForMainFrame() { return true; }
            public boolean hasGesture() { return gesture; }
            public boolean isRedirect() { return false; }
            public String getMethod() { return "GET"; }
            public Map<String, String> getRequestHeaders() { return Collections.emptyMap(); }
        };
    }

    @Test public void onlyConsoleTapOpensDialogAndReturningRefreshesStatus() {
        DockService service = Robolectric.buildService(DockService.class).create().get();
        shadowOf(RuntimeEnvironment.getApplication()).setComponentNameAndServiceForBindService(
            new ComponentName(service, DockService.class), service.onBind(new Intent()));
        try (var ctrl = Robolectric.buildActivity(MainActivity.class).setup()) {
            MainActivity a = ctrl.get();
            WebView web = ReflectionHelpers.getField(a, "web");
            WebViewClient client = web.getWebViewClient();
            String origin = "http://127.0.0.1:18001";
            ReflectionHelpers.setField(a, "shown", origin + "/");
            assertTrue(client.shouldOverrideUrlLoading(web, click(origin, false)));
            assertTrue(client.shouldOverrideUrlLoading(web, click("http://127.0.0.1:18002", true)));
            assertNull(ShadowAlertDialog.getLatestAlertDialog());
            assertTrue(client.shouldOverrideUrlLoading(web, click(origin, true)));
            assertTrue(ShadowAlertDialog.getLatestAlertDialog().isShowing());
            ShadowAlertDialog.getLatestAlertDialog().dismiss();
            ctrl.pause();
            shadowOf(a.getSystemService(PowerManager.class)).setIgnoringBatteryOptimizations(a.getPackageName(), true);
            ctrl.resume();
            assertTrue(shadowOf(web).getLastEvaluatedJavascript().contains("已免"));
        }
    }
}
