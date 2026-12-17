package top.venuslee.cpadock;

import android.app.Activity;
import android.app.ActivityManager;
import android.app.AlertDialog;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.content.Intent;
import android.net.Uri;
import android.os.Build;
import android.os.PowerManager;
import android.provider.Settings;
import android.widget.Toast;

import java.util.Locale;

// Settings are opened only after a tap. Android and OEM policies are separate
// and only the system can grant an exemption.
final class BackgroundSettings {
    private final Activity activity;
    private final Uri app;

    BackgroundSettings(Activity activity) {
        this.activity = activity;
        app = Uri.fromParts("package", activity.getPackageName(), null);
    }

    private boolean exempt() {
        PowerManager power = activity.getSystemService(PowerManager.class);
        return power != null && power.isIgnoringBatteryOptimizations(activity.getPackageName());
    }

    private boolean restricted() {
        ActivityManager manager = activity.getSystemService(ActivityManager.class);
        return Build.VERSION.SDK_INT >= 28 && manager != null && manager.isBackgroundRestricted();
    }

    private boolean notifications() {
        NotificationManager manager = activity.getSystemService(NotificationManager.class);
        if (manager == null || !manager.areNotificationsEnabled()) return false;
        NotificationChannel channel = manager.getNotificationChannel("dock");
        return channel == null || channel.getImportance() != NotificationManager.IMPORTANCE_NONE;
    }

    String summary() {
        if (restricted()) return "后台受限 · 请在应用耗电管理中选择「无限制」";
        if (!exempt()) return "系统正在优化用电 · 锁屏断连时建议设为无限制";
        if (!notifications()) return "已免电池优化 · 前台通知未开启";
        return "已免系统电池优化 · 厂商限制需单独确认";
    }

    void show() {
        String[] options = {
            exempt() ? "电池优化 · 已豁免，查看列表" : "申请不优化电池 · 可能增加耗电",
            restricted() ? "后台受限 · 去设为无限制" : "后台用电 · 检查厂商省电策略",
            "自启动管理 · 部分品牌可用",
            notifications() ? "运行通知 · 已开启" : "运行通知 · 去开启",
            "CPA Dock 应用详情"
        };
        new AlertDialog.Builder(activity).setTitle("后台保活")
            .setItems(options, (dialog, index) -> open(index))
            .setNegativeButton("返回", null).show();
    }

    void open(int index) {
        switch (index) {
            case 0:
                if (!exempt() && launch(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, app))) return;
                if (launch(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))) {
                    hint("找到 CPA Dock，按需选择「不优化」");
                    return;
                }
                break;
            case 1:
            case 2:
                if (openVendor(index == 2)) {
                    hint(index == 2 ? "请允许 CPA Dock 自启动" : "请选择「无限制」或允许后台用电");
                    return;
                }
                break;
            case 3:
                if (launch(new Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                        .putExtra(Settings.EXTRA_APP_PACKAGE, activity.getPackageName()))) return;
                break;
        }
        if (!launch(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, app))) {
            hint("请从系统设置 → 应用 → CPA Dock 检查后台用电和通知");
        } else if (index != 4) {
            hint("请在应用详情中检查后台用电、权限或通知");
        }
    }

    private boolean openVendor(boolean startup) {
        String vendor = (Build.MANUFACTURER + " " + Build.BRAND).toLowerCase(Locale.ROOT);
        if (vendor.matches(".*(xiaomi|redmi|poco).*")) {
            if (startup) return launch(new Intent().setClassName("com.miui.securitycenter",
                "com.miui.permcenter.autostart.AutoStartManagementActivity"));
            return launch(new Intent().setClassName("com.miui.powerkeeper",
                "com.miui.powerkeeper.ui.HiddenAppsConfigActivity")
                .putExtra("package_name", activity.getPackageName()).putExtra("package_label", "CPA Dock"));
        }
        if (vendor.matches(".*(vivo|iqoo).*")) {
            return launch(startup
                ? new Intent().setClassName("com.vivo.permissionmanager", "com.vivo.permissionmanager.activity.BgStartUpManagerActivity")
                : new Intent().setClassName("com.vivo.abe", "com.vivo.applicationbehaviorengine.ui.ExcessivePowerManagerActivity"));
        }
        if (vendor.matches(".*(oppo|oneplus|realme|oplus).*")) {
            return launch(startup
                ? new Intent().setClassName("com.oplus.safecenter", "com.oplus.safecenter.permission.startup.StartupAppListActivity")
                : new Intent().setClassName("com.oplus.battery", "com.oplus.powermanager.fuelgaue.PowerUsageModelActivity"));
        }
        if (vendor.matches(".*(honor|huawei).*")) {
            String pkg = (vendor.contains("honor") ? "com.hihonor" : "com.huawei") + ".systemmanager";
            return launch(new Intent().setClassName(pkg, pkg + (startup
                ? ".startupmgr.ui.StartupNormalAppListActivity" : ".power.ui.BgPowerManagerActivity")));
        }
        if (!startup && vendor.contains("samsung")) {
            return launch(new Intent().setClassName("com.samsung.android.lool", "com.samsung.android.sm.battery.ui.BatteryActivity"));
        }
        return false;
    }

    private boolean launch(Intent intent) {
        try {
            activity.startActivity(intent);
            return true;
        } catch (RuntimeException unavailable) {
            return false;
        }
    }

    private void hint(String text) {
        Toast.makeText(activity, text, Toast.LENGTH_LONG).show();
    }
}
