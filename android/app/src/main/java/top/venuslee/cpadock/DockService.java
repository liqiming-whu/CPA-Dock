package top.venuslee.cpadock;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.os.Binder;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import java.io.BufferedReader;
import java.io.File;
import java.io.IOException;
import java.io.InputStreamReader;
import java.net.InetAddress;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.concurrent.TimeUnit;
import java.util.zip.ZipInputStream;
import java.util.zip.ZipEntry;

public final class DockService extends Service {
    public interface Listener { void changed(String url,String message); }
    public final class LocalBinder extends Binder { DockService service(){return DockService.this;} }
    private final Handler ui = new Handler(Looper.getMainLooper());
    private Listener listener;
    private volatile Process child;
    private volatile boolean ending;
    private boolean started;
    private String url;
    private String message;

    @Override public IBinder onBind(Intent intent){return new LocalBinder();}
    void listen(Listener l){listener=l;if(l!=null)l.changed(url,message);}
    private void state(String u,String msg){url=u;message=msg;if(listener!=null)listener.changed(u,msg);}
    @Override public int onStartCommand(Intent intent,int flags,int id){
        if(intent!=null && "top.venuslee.cpadock.STOP".equals(intent.getAction())){
            stopWorker();
            if(!started)stopSelf(id);
            return START_NOT_STICKY;
        }
        getSystemService(NotificationManager.class).createNotificationChannel(
            new NotificationChannel("dock","本机代理",NotificationManager.IMPORTANCE_LOW));
        PendingIntent open = PendingIntent.getActivity(this,1,new Intent(this,MainActivity.class),PendingIntent.FLAG_IMMUTABLE);
        PendingIntent end = PendingIntent.getService(this,2,new Intent(this,DockService.class)
            .setAction("top.venuslee.cpadock.STOP"),PendingIntent.FLAG_IMMUTABLE);
        startForeground(101,new Notification.Builder(this,"dock").setSmallIcon(R.drawable.ic_status)
            .setContentTitle("CPA Dock").setContentText("本机控制台正在运行").setContentIntent(open)
            .setOngoing(true).addAction(new Notification.Action.Builder(android.R.drawable.ic_delete,"退出",end).build()).build());
        if(!started){
            started=true;ending=false;state(null,null);
            new Thread(this::runWorker,"dock-launcher").start();
        }
        // When Android reclaims the process it may restart this foreground
        // service with a null intent. Explicit stops never take this route.
        return ending ? START_NOT_STICKY : START_STICKY;
    }
    private void unpack(File base)throws IOException{
        File stamp=new File(base,"runtime-1.ready");
        if(!stamp.isFile()||!new File(base,"rootfs/lib/ld-linux-aarch64.so.1").isFile()){
            String prefix=base.getCanonicalPath()+File.separator;
            try(ZipInputStream in=new ZipInputStream(getAssets().open("runtime.zip"))){
                ZipEntry z;
                while((z=in.getNextEntry())!=null){
                    File f=new File(base,z.getName());
                    if(!f.getCanonicalPath().startsWith(prefix)||
                       !(z.getName().startsWith("lib/")||z.getName().startsWith("rootfs/")))
                        throw new IOException("bad entry");
                    if(z.isDirectory()){Files.createDirectories(f.toPath());continue;}
                    Files.createDirectories(f.getParentFile().toPath());
                    Files.copy(in,f.toPath(),java.nio.file.StandardCopyOption.REPLACE_EXISTING);
                    if(z.getName().contains(".so"))f.setExecutable(true,true);
                }
            }
            Files.write(stamp.toPath(),new byte[]{1});
        }
        for(String name:new String[]{"tmp","rootfs/dev","rootfs/proc","rootfs/sys","rootfs/tmp","rootfs/opt/cpa","instance"})
            Files.createDirectories(new File(base,name).toPath());
        StringBuilder resolvers=new StringBuilder();
        ConnectivityManager cm=getSystemService(ConnectivityManager.class);
        LinkProperties lp=cm.getLinkProperties(cm.getActiveNetwork());
        if(lp!=null)for(InetAddress address:lp.getDnsServers()){
            String s=address.getHostAddress();
            if(s!=null&&!s.contains("%"))resolvers.append("nameserver ").append(s).append("\n");
        }
        if(resolvers.length()==0)resolvers.append("nameserver 1.1.1.1\nnameserver 8.8.8.8\n");
        Files.write(new File(base,"rootfs/etc/resolv.conf").toPath(),resolvers.toString().getBytes(StandardCharsets.UTF_8));
    }
    private void runWorker(){
        String result="服务启动失败，请检查设备架构、空间和系统限制。点这里重试";
        try{
            File base=new File(getFilesDir(),"cpadock");
            File lib=new File(getApplicationInfo().nativeLibraryDir);
            Files.createDirectories(base.toPath());
            unpack(base);
            if(ending)return;
            ProcessBuilder pb=new ProcessBuilder(new File(lib,"libcpadock.so").getPath(),
                "--data",base.getAbsolutePath(),"--native-dir",lib.getAbsolutePath());
            pb.directory(base);
            pb.environment().put("HOME",base.getAbsolutePath());
            pb.environment().put("TMPDIR",new File(base,"tmp").getAbsolutePath());
            pb.environment().put("SSL_CERT_FILE",new File(base,"rootfs/etc/ssl/certs/ca-certificates.crt").getAbsolutePath());
            pb.redirectErrorStream(true);
            for(int attempt=0;attempt<2&&!ending;attempt++){
                // The former controller can still hold run.lock briefly after
                // the OS recreates the service. Retry only an abnormal exit.
                if(attempt>0){
                    ui.post(()->{if(!ending)state(null,null);});
                    TimeUnit.SECONDS.sleep(4);
                    if(ending)break;
                }
                Process p=pb.start();child=p;
                if(ending)p.destroy();
                try(BufferedReader r=new BufferedReader(new InputStreamReader(p.getInputStream(),StandardCharsets.UTF_8))){
                    for(String line;(line=r.readLine())!=null;){
                        if(!line.matches("http://127\\.0\\.0\\.1:[0-9]{1,5}/#[0-9a-f]{64}"))continue;
                        String target=line;
                        ui.post(()->{if(started&&!ending)state(target,null);});
                    }
                }
                if(p.waitFor()==0||ending){
                    result="CPA Dock 已退出。点这里重新启动";
                    break;
                }
            }
        }catch(IOException|RuntimeException ignored){
            // Never send application keys or session URLs to logcat.
        }catch(InterruptedException e){Thread.currentThread().interrupt();}
        finally{
            Process p=child;child=null;
            if(p!=null && p.isAlive())p.destroy();
            String msg=ending?"服务已停止。点这里重新启动":result;
            ui.post(()->{started=false;state(null,msg);stopForeground(STOP_FOREGROUND_REMOVE);stopSelf();});
        }
    }
    private void stopWorker(){
        ending=true;
        Process p=child;
        if(p!=null){
            p.destroy();
            new Thread(()->{
                try{if(!p.waitFor(9,TimeUnit.SECONDS))p.destroyForcibly();}
                catch(InterruptedException e){Thread.currentThread().interrupt();}
            },"dock-shutdown").start();
        }
    }
    @Override public void onDestroy(){stopWorker();listener=null;super.onDestroy();}
}
