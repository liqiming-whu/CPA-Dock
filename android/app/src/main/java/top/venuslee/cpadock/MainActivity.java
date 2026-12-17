package top.venuslee.cpadock;

import android.Manifest;
import android.annotation.SuppressLint;
import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.ComponentName;
import android.content.Intent;
import android.content.ServiceConnection;
import android.content.pm.PackageManager;
import android.graphics.Insets;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.IBinder;
import android.view.Gravity;
import android.view.View;
import android.view.WindowInsets;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.TextView;
import android.widget.Toast;
import org.json.JSONObject;

public final class MainActivity extends Activity {
    private WebView web;
    private TextView splash;
    private DockService bound;
    private String shown;
    private boolean connected;
    private BackgroundSettings background;
    private final ServiceConnection connection = new ServiceConnection() {
        @Override public void onServiceConnected(ComponentName component, IBinder binder) {
            bound = ((DockService.LocalBinder) binder).service();
            bound.listen(MainActivity.this::display);
        }
        @Override public void onServiceDisconnected(ComponentName component) {
            bound = null;
            display(null, "服务已关闭，点这里重新启动");
        }
    };

    @Override @SuppressLint("SetJavaScriptEnabled")
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        FrameLayout root = new FrameLayout(this);
        if (Build.VERSION.SDK_INT >= 35) {
            root.setOnApplyWindowInsetsListener((view, insets) -> {
                Insets i = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                view.setPadding(i.left, i.top, i.right, i.bottom);
                return insets;
            });
        }
        web = new WebView(this);
        background = new BackgroundSettings(this);
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        s.setSaveFormData(false);
        s.setCacheMode(WebSettings.LOAD_NO_CACHE);
        s.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        // Only our isolated control page lives here. No JS-to-Java bridge, no
        // access by third-party login pages to the controller's session.
        web.setWebViewClient(new WebViewClient(){
            @Override public void onPageFinished(WebView view, String url) {
                refreshBackground();
            }
            @Override public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
                Uri u = request.getUrl();
                if (!request.isForMainFrame()) return true;
                if ("http".equals(u.getScheme()) && "127.0.0.1".equals(u.getHost()) && u.getUserInfo() == null) {
                    if (shown != null && u.getPort() == Uri.parse(shown).getPort() &&
                            "/android/background".equals(u.getPath()) && request.hasGesture() && !request.isRedirect()) {
                        background.show();
                        return true;
                    }
                    if (shown != null && u.getPort() == Uri.parse(shown).getPort() && "/".equals(u.getPath())) return false;
                    if ("/management.html".equals(u.getPath()) && u.getPort() >= 1024 && request.hasGesture()) {
                        try {startActivity(new Intent(Intent.ACTION_VIEW,u).addCategory(Intent.CATEGORY_BROWSABLE));}
                        catch (ActivityNotFoundException e) {Toast.makeText(MainActivity.this,"请安装可打开管理页的浏览器", Toast.LENGTH_LONG).show();}
                    }
                }
                return true;
            }
        });
        root.addView(web);
        splash = new TextView(this);
        splash.setGravity(Gravity.CENTER);
        splash.setTextSize(17);
        splash.setTextColor(0xff184d4a);
        splash.setPadding(40,40,40,40);
        splash.setBackgroundColor(0xfff4f7f6);
        root.addView(splash);
        setContentView(root);
        if(Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED)
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS},1);
        attach();
    }
    @Override protected void onResume() {
        super.onResume();
        refreshBackground();
    }
    private void refreshBackground() {
        if (shown == null || isFinishing() || isDestroyed()) return;
        String origin = "http://127.0.0.1:" + Uri.parse(shown).getPort();
        web.evaluateJavascript("if(location.origin===" + JSONObject.quote(origin) + "){" +
            "const label=document.getElementById('battery-state');if(label)label.textContent=" +
            JSONObject.quote(background.summary()) + ";}", null);
    }
    private void attach(){
        splash.setText("CPA Dock\n正在准备本机服务…");
        splash.setOnClickListener(null);
        Intent intent = new Intent(this,DockService.class);
        startForegroundService(intent);
        if (!connected) connected = bindService(intent,connection,BIND_AUTO_CREATE);
    }
    private void display(String link,String message){
        if(isFinishing() || isDestroyed())return;
        if(link!=null && link.matches("http://127\\.0\\.0\\.1:[0-9]{1,5}/#[0-9a-f]{64}")){
            if(!link.equals(shown))web.loadUrl(link);
            shown=link;
            splash.setVisibility(View.GONE);
        } else {
            shown=null;
            splash.setVisibility(View.VISIBLE);
            splash.setText(message==null?"CPA Dock\n正在启动…":message);
            splash.setOnClickListener(message==null?null:v->attach());
        }
    }
    @Override protected void onDestroy(){
        if(bound!=null)bound.listen(null);
        if(connected)unbindService(connection);
        web.stopLoading();
        web.destroy();
        super.onDestroy();
    }
}
