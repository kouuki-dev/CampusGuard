using System;
using System.IO;
using System.Net;
using System.Net.NetworkInformation;
using System.Linq;
using System.Text;
using System.Text.RegularExpressions;
using System.Windows.Forms;
using System.Drawing;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Threading.Tasks;
using Microsoft.Win32;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;
using Json=System.Web.Script.Serialization.JavaScriptSerializer;

class Boot {
 public static string dir=Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),"CampusLinkCUCC");
 public static string lib=Path.Combine(dir,"wv2903");
 [STAThread] static int Main(string[] args){
  bool test=args.Contains("/test");
  bool first;
  using(var guard=new System.Threading.Mutex(true,"Local\\CampusLinkCUCC_v1"+(test?"test":""),out first)){
   if(!first){MessageBox.Show("程序正在运行，请双击系统托盘中的助手图标。");return 0;}
   try{
    Directory.CreateDirectory(lib);
    var a=Assembly.GetExecutingAssembly();
    foreach(string n in a.GetManifestResourceNames()){
     using(var s=a.GetManifestResourceStream(n))using(var m=new MemoryStream()){
      s.CopyTo(m);var b=m.ToArray();string f=Path.Combine(lib,n);
      if(!File.Exists(f)||!File.ReadAllBytes(f).SequenceEqual(b))File.WriteAllBytes(f,b);
     }
    }
    AppDomain.CurrentDomain.AssemblyResolve+=(o,e)=>{
     var n=new AssemblyName(e.Name).Name;
     return n.StartsWith("Microsoft.Web.WebView2.")?Assembly.LoadFrom(Path.Combine(lib,n+".dll")):null;
    };
    return Run(test,args.Contains("/quiet"));
   }catch(Exception ex){if(test)Console.WriteLine(ex);else MessageBox.Show("启动失败，请检查目录权限和系统组件。"+ex.GetType().Name);return 1;}
  }
 }
 [System.Runtime.CompilerServices.MethodImpl(System.Runtime.CompilerServices.MethodImplOptions.NoInlining)]
 static int Run(bool test,bool quiet){
  Application.EnableVisualStyles();Application.SetCompatibleTextRenderingDefault(false);
  if(test)return App.Test();
  Application.Run(new App(quiet));return 0;
 }
}
class CampusNetwork {
 public static readonly string[] Names={"有线网络","SZTU","SZTU-student"};
 [DllImport("wlanapi.dll")]static extern uint WlanOpenHandle(uint version,IntPtr reserved,out uint negotiated,out IntPtr handle);
 [DllImport("wlanapi.dll")]static extern uint WlanQueryInterface(IntPtr h,ref Guid id,int opcode,IntPtr reserved,out uint size,out IntPtr data,IntPtr type);
 [DllImport("wlanapi.dll")]static extern void WlanFreeMemory(IntPtr data);
 [DllImport("wlanapi.dll")]static extern uint WlanCloseHandle(IntPtr h,IntPtr reserved);
 // Prefix of WLAN_CONNECTION_ATTRIBUTES through the association SSID.
 [StructLayout(LayoutKind.Sequential,CharSet=CharSet.Unicode)]
 struct Connection {
  public int state,mode;
  [MarshalAs(UnmanagedType.ByValTStr,SizeConst=256)]public string profile;
  public uint length;
  [MarshalAs(UnmanagedType.ByValArray,SizeConst=32)]public byte[] ssid;
 }
 public static bool Match(int mode,NetworkInterfaceType type,string name){
  if(mode==0)return type==NetworkInterfaceType.Ethernet;
  return mode>0&&mode<Names.Length&&type==NetworkInterfaceType.Wireless80211&&name==Names[mode];
 }
 public static string Connected(string adapter){
  Guid g=new Guid(adapter);uint negotiated,size;IntPtr h,data=IntPtr.Zero;
  var result=WlanOpenHandle(2,IntPtr.Zero,out negotiated,out h);
  if(result!=0)throw new System.ComponentModel.Win32Exception((int)result);
  try{
   const int CurrentConnection=7;
   result=WlanQueryInterface(h,ref g,CurrentConnection,IntPtr.Zero,out size,out data,IntPtr.Zero);
   // ERROR_NOT_FOUND (1168) / ERROR_INVALID_STATE (5023): this adapter is disconnected; keep scanning others.
   if(result==1168||result==5023)return null;
   if(result!=0)throw new System.ComponentModel.Win32Exception((int)result);
   if(data==IntPtr.Zero||size<Marshal.SizeOf(typeof(Connection)))return null;
   var c=(Connection)Marshal.PtrToStructure(data,typeof(Connection));
   return c.state==1&&c.length<=32?Encoding.UTF8.GetString(c.ssid,0,(int)c.length):null;
  }finally{if(data!=IntPtr.Zero)WlanFreeMemory(data);WlanCloseHandle(h,IntPtr.Zero);}
 }
}
class Link {
 public string ip,key;
 [DllImport("iphlpapi.dll")]static extern int SendARP(uint dest,uint src,byte[] mac,ref int len);
 [DllImport("iphlpapi.dll")]static extern int GetBestInterface(uint dest,out int index);
 static uint Num(IPAddress a){return BitConverter.ToUInt32(a.GetAddressBytes(),0);}
 public const string root="http://172.19.0.5";
 public static Link Find(int mode=0){
  int idx;if(GetBestInterface(Num(IPAddress.Parse("172.19.0.5")),out idx)!=0)return null;
  foreach(var n in NetworkInterface.GetAllNetworkInterfaces().OrderByDescending(x=>{if(x.OperationalStatus!=OperationalStatus.Up||!x.Supports(NetworkInterfaceComponent.IPv4))return false;var ipv4=x.GetIPProperties().GetIPv4Properties();return ipv4!=null&&ipv4.Index==idx;})){
   if(n.OperationalStatus!=OperationalStatus.Up||!n.Supports(NetworkInterfaceComponent.IPv4))continue;
   if(mode!=0&&n.NetworkInterfaceType!=NetworkInterfaceType.Wireless80211)continue;
   var p=n.GetIPProperties();var v=p.GetIPv4Properties();if(v==null||Regex.IsMatch(n.Description,"VPN|VMware|Virtual|Hyper-V|TAP|Tunnel",RegexOptions.IgnoreCase))continue;
   if(!CampusNetwork.Match(mode,n.NetworkInterfaceType,mode==0?null:CampusNetwork.Connected(n.Id)))continue;
   foreach(var g in p.GatewayAddresses.Where(x=>x.Address.AddressFamily==System.Net.Sockets.AddressFamily.InterNetwork))
   foreach(var a in p.UnicastAddresses.Where(x=>x.Address.AddressFamily==System.Net.Sockets.AddressFamily.InterNetwork)){
    int len=6;var mac=new byte[6];
    if(SendARP(Num(g.Address),Num(a.Address),mac,ref len)==0&&len==6)
     return new Link{ip=a.Address.ToString(),key=n.Id+"|"+g.Address+"|"+BitConverter.ToString(mac)};
   }
  }return null;
 }
 public string Get(string url,bool local,bool wired=false){
  try{
   var q=(HttpWebRequest)WebRequest.Create(url);q.Proxy=null;q.AllowAutoRedirect=false;q.Timeout=q.ReadWriteTimeout=4200;q.KeepAlive=false;
   q.CachePolicy=new System.Net.Cache.RequestCachePolicy(System.Net.Cache.RequestCacheLevel.NoCacheNoStore);
   if(local||wired)q.ServicePoint.BindIPEndPointDelegate=(s,r,i)=>i==0?new IPEndPoint(IPAddress.Parse(ip),0):null;
   using(var res=(HttpWebResponse)q.GetResponse()){
    if(res.StatusCode!=HttpStatusCode.OK||(local&&!(res.Headers["SRunFlag"]??res.Headers["Srun-Server"]??"").Contains("SRun")))return "";
    using(var rd=new StreamReader(res.GetResponseStream())){var b=new char[65536];return new string(b,0,rd.ReadBlock(b,0,b.Length)).Trim();}
   }
  }catch{return "";}
 }
 public bool Internet(){return Get("http://www.msftconnecttest.com/connecttest.txt",false,true)=="Microsoft Connect Test"||Get("http://detectportal.firefox.com/canonical.html",false,true).Contains("<meta http-equiv=\"refresh\" content=\"0;url=https://support.mozilla.org/kb/captive-portal\"");}
 public string Page(){
  var m=Regex.Match(Get(root+"/index_1.html",true),@"/srun_portal_pc\?ac_id=\d+&amp;theme=cucc");
  if(!m.Success)return null;
  string url=root+m.Value.Replace("&amp;","&"),html=Get(url,true);
  return html.Contains("id=\"login-account\"")&&html.Contains("value=\"@cucc\"")&&html.Contains("\""+ip+"\"")?url:null;
 }
 public string State(string expected=null){
  var raw=Get(root+"/cgi-bin/rad_user_info?callback=cb&_="+DateTime.UtcNow.Ticks,true);
  var m=Regex.Match(raw,"^cb\\((.*)\\);?$");if(!m.Success)return "";
  var data=new Json().Deserialize<System.Collections.Generic.Dictionary<string,object>>(m.Groups[1].Value);
  if(data==null||!data.ContainsKey("error"))return "";
  if(expected!=null&&Convert.ToString(data["error"])=="ok"&&data.ContainsKey("user_name")&&!String.Equals(Regex.Replace(Convert.ToString(data["user_name"]),"@cucc$","",RegexOptions.IgnoreCase),expected,StringComparison.OrdinalIgnoreCase))return "different";
  return Convert.ToString(data["error"]);
 }
}
class Config{
 public string User,Password,Key;public bool Auto;public int Mode;
 public static string file=Path.Combine(Boot.dir,"settings.bin");
 public byte[] Pack(){return ProtectedData.Protect(Encoding.UTF8.GetBytes(new Json().Serialize(this)),null,DataProtectionScope.CurrentUser);}
 public static Config Unpack(byte[] b){return new Json().Deserialize<Config>(Encoding.UTF8.GetString(ProtectedData.Unprotect(b,null,DataProtectionScope.CurrentUser)));}
}
class App:ApplicationContext{
 const string title="校园网守护 CampusGuard",run=@"Software\Microsoft\Windows\CurrentVersion\Run",id="CampusLinkCUCC";
 static string log=Path.Combine(Boot.dir,"status.txt");
 Form f=new Form();TextBox user=new TextBox(),pass=new TextBox();
 CheckBox start=new CheckBox(),auto=new CheckBox();
 ComboBox network=new ComboBox{DropDownStyle=ComboBoxStyle.DropDownList};
 Label status=new Label();Button save=new Button(),clear=new Button();
 NotifyIcon tray=new NotifyIcon();Timer timer=new Timer{Interval=30000};
 Config cfg;bool busy,paused;int failures;DateTime next;string last="";
 static void Startup(bool enable){
  using(var k=Registry.CurrentUser.CreateSubKey(run)){
   if(enable)k.SetValue(id,"\""+Application.ExecutablePath+"\" /quiet");else k.DeleteValue(id,false);
  }
 }
 void Report(string msg){
  status.Text=msg;string tip=title+" · "+msg;tray.Text=tip.Length>63?tip.Substring(0,63):tip;
  if(last==msg)return;last=msg;
  try{if(File.Exists(log)&&new FileInfo(log).Length>131072)File.Delete(log);
   File.AppendAllText(log,DateTime.Now.ToString("yyyy-MM-dd HH:mm:ss")+"  "+msg+Environment.NewLine);}catch{}
 }
 void Add(Control c,string text,int x,int y,int w,int h){
  c.Text=text;c.SetBounds(x,y,w,h);f.Controls.Add(c);
 }
 void Show(){f.Show();f.WindowState=FormWindowState.Normal;f.Activate();}
 public App(bool quiet){
  f.Text=title+" 1.3.0";f.ClientSize=new Size(430,458);f.Font=new Font("Microsoft YaHei UI",10);
  f.BackColor=Color.White;f.FormBorderStyle=FormBorderStyle.FixedDialog;f.MaximizeBox=false;f.StartPosition=FormStartPosition.CenterScreen;
  var heading=new Label{Font=new Font(f.Font.FontFamily,16,FontStyle.Bold)};
  Add(heading,"校园网守护",24,20,380,39);
  Add(status,"请先连接要使用的校园网络",26,65,385,42);status.ForeColor=Color.Teal;
  Add(new Label(),"网络",26,117,60,28);Add(network,"",90,114,310,30);
  network.Items.AddRange(CampusNetwork.Names);
  Add(new Label(),"账号",26,165,60,28);Add(user,"",90,162,310,30);
  Add(new Label(),"密码",26,208,60,28);Add(pass,"",90,205,310,30);pass.UseSystemPasswordChar=true;
  Add(start,"登录 Windows 后自动启动",26,248,355,27);
  Add(auto,"每 30 秒检测，掉线时自动登录",26,278,380,27);
  Add(new Label{ForeColor=Color.DimGray},"仅适配北区联通。密码留空沿用原密码，凭据由 Windows 加密。学校使用 HTTP，请仅在可信校园网保存。",26,318,380,65);
  Add(clear,"清除配置",26,393,120,40);Add(save,"保存并登录",165,393,235,40);
  save.FlatStyle=FlatStyle.Flat;save.BackColor=Color.Teal;save.ForeColor=Color.White;f.AcceptButton=save;
  try{if(File.Exists(Config.file))cfg=Config.Unpack(File.ReadAllBytes(Config.file));}catch{Report("配置无法读取，请重新填写");}
  if(cfg!=null&&(cfg.Mode<0||cfg.Mode>=CampusNetwork.Names.Length))cfg=null;
  network.SelectedIndex=cfg==null?0:cfg.Mode;
  network.SelectedIndexChanged+=(o,e)=>Report(network.SelectedIndex==0?"请插好校园网网线后保存":"请先在 Windows 连接 "+network.Text+" 后保存");
  start.Checked=cfg==null||Registry.GetValue(@"HKEY_CURRENT_USER\"+run,id,null)!=null;
  auto.Checked=cfg==null||cfg.Auto;
  if(cfg!=null){user.Text=cfg.User;pass.Text="";Report("已保存密码，留空可沿用");}
    var menu=new ContextMenuStrip();
  menu.Items.Add("开机启动开关",null,(o,e)=>{
   try{bool on=Registry.GetValue(@"HKEY_CURRENT_USER\"+run,id,null)==null;
    Startup(on);start.Checked=on;Report(on?"已开启登录后启动":"已关闭登录后启动");}
   catch{Report("启动项修改失败");}
  });
  menu.Items.Add("账号与启动设置",null,(o,e)=>Show());
  menu.Items.Add("显示下一次登录页面",null,(o,e)=>{visibleTest=true;Report("下次登录将显示学校页面");});
  menu.Items.Add("立即检测",null,(o,e)=>Check(true,null));
  var pause=new ToolStripMenuItem("暂停自动登录"){CheckOnClick=true};menu.Items.Add(pause);
  pause.CheckedChanged+=(o,e)=>{paused=pause.Checked;Report(paused?"已暂停自动登录":"已恢复检测");};
  menu.Items.Add("查看运行日志",null,(o,e)=>{if(File.Exists(log))System.Diagnostics.Process.Start("notepad.exe","\""+log+"\"");});
  menu.Items.Add("退出",null,(o,e)=>{timer.Stop();tray.Dispose();ExitThread();});
  tray.Icon=f.Icon=SystemIcons.Information;tray.ContextMenuStrip=menu;tray.Visible=true;tray.DoubleClick+=(o,e)=>Show();
  f.FormClosing+=(o,e)=>{if(e.CloseReason==CloseReason.UserClosing){e.Cancel=true;pass.Clear();network.SelectedIndex=cfg==null?0:cfg.Mode;f.Hide();}};
  save.Click+=(o,e)=>{
   string u=Regex.Replace(user.Text.Trim(),"@cucc$","",RegexOptions.IgnoreCase);
   string p=pass.Text;if(p==""&&cfg!=null&&u==cfg.User)p=cfg.Password;
   if(u==""||p==""||u.Contains("@")){Report("请填写北区联通账号和密码");return;}
   Check(true,new Config{User=u,Password=p,Mode=network.SelectedIndex,Auto=auto.Checked});
  };
  clear.Click+=(o,e)=>{
   if(MessageBox.Show("删除本机账号、密码、日志和启动项？",title,MessageBoxButtons.YesNo)!=DialogResult.Yes)return;
   try{Startup(false);File.Delete(Config.file);File.Delete(Config.file+".new");File.Delete(log);cfg=null;network.SelectedIndex=0;user.Clear();pass.Clear();start.Checked=false;Report("配置已清除");}catch{Report("清除失败，请检查权限");}
  };
  timer.Tick+=(o,e)=>Check(false,null);timer.Start();
  if(!quiet||cfg==null)Show();
  var handle=f.Handle;f.BeginInvoke(new Action(()=>Check(false,null)));
 }
 async void Check(bool manual,Config edit){
  if(busy)return;
  if(edit==null&&cfg==null){if(manual)Show();return;}
  if(!manual&&network.SelectedIndex!=cfg.Mode&&f.Visible)return;
  if(!manual&&(paused||!cfg.Auto||DateTime.UtcNow<next||failures>=3))return;
  busy=true;network.Enabled=save.Enabled=clear.Enabled=false;
  try{
   int mode=(edit??cfg).Mode;
   string label=CampusNetwork.Names[mode];
   var l=await Task.Run(()=>Link.Find(mode));
   if(l==null){Report(mode==0?"未检测到可用的有线网关":"未连接 "+label+" 或尚未获取网关");return;}
   if(edit==null&&cfg.Key!=l.key){Report("网关已变，若在学校请重新保存");return;}
   string state=await Task.Run(()=>l.State(edit==null?cfg.User:edit.User));
   if(state=="different"&&edit==null){Report("已在线，但当前账号与保存账号不同");return;}
   if(edit==null&&state=="ok"){failures=0;Report(label+" 已认证");return;}
   if(state=="speed_limit_error"&&edit==null){next=DateTime.UtcNow.AddSeconds(30);Report("学校查询过于频繁，稍后重试");return;}
   if(edit==null&&state!="not_online_error"){Report("校园网未返回明确状态，稍后重试");return;}
   string url=await Task.Run(()=>l.Page());
   if(url==null){Report("未确认北区联通页面，已跳过");return;}
   if(edit!=null){
        edit.Key=l.key;
    var bytes=edit.Pack();Config.Unpack(bytes);
    string temp=Config.file+".new";
    File.WriteAllBytes(temp,bytes);
    if(File.Exists(Config.file))File.Replace(temp,Config.file,null);else File.Move(temp,Config.file);
    cfg=edit;pass.Clear();Startup(start.Checked);
    failures=0;Report("配置已保存");
   }
   
   if(state=="different"){Report("配置已保存，当前在线账号不同");return;}
   if(state=="ok"){Report("已保存 · 校园网已认证，未重复登录");return;}
   if(state=="speed_limit_error"){next=DateTime.UtcNow.AddSeconds(30);Report(edit!=null?"配置已保存，学校接口限流，稍后自动重试":"学校查询过于频繁，稍后重试");return;}
   if(state!="not_online_error"){Report("认证状态未知，已跳过");return;}
   if(await Task.Run(()=>l.Internet())){Report(label+" 外网可用，未提交登录");return;}
   if(!manual&&paused)return;
   Report("正在登录校园网");
   failures++;next=DateTime.UtcNow.AddMinutes(2);
   if(await Login(l,url,cfg,()=>manual||!paused)){
    failures=0;next=DateTime.MinValue;Report("校园网认证成功");
   }else Report(failures>=3?"已暂停，请查看日志后重新保存":"未确认成功，请查看上一条日志");
  }catch(System.ComponentModel.Win32Exception ex){Report(ex.NativeErrorCode==5?"无法读取 Wi-Fi 名称，请检查 Windows 定位权限":"无线查询失败，错误码 "+ex.NativeErrorCode);}catch(CryptographicException){Report("Windows 加密失败，未保存新密码");}catch(Exception ex){Report("异常类型 "+ex.GetType().Name);Report(failures>=3?"已暂停，请检查设置后重新保存":"操作失败，请检查网络、权限或 WebView2");}
  finally{busy=false;network.Enabled=clear.Enabled=save.Enabled=true;}
 }
 static bool loader;
 bool visibleTest;
 static string Decode(string body){
  int a=body.IndexOf('{'),b=body.LastIndexOf('}');
  if(a<0||b<a)return "认证回执格式异常";
  var d=new Json().Deserialize<System.Collections.Generic.Dictionary<string,object>>(body.Substring(a,b-a+1));
  if(d==null)return "认证回执格式异常";
  string fields="";
  foreach(string k in new[]{"ecode","error","error_msg","ploy_msg","res","suc_msg"}){
   if(d.ContainsKey(k))fields+=" "+Convert.ToString(d[k]);
  }
  if(Regex.IsMatch(fields,"E2553|LdapBindError|ldapFirstEntryError|FailedToVerify|密[码碼]错误"))return "学校拒绝：账号或密码错误";
  if(fields.Contains("E2531"))return "学校拒绝：用户不存在 E2531";
  if(fields.Contains("E2620"))return "学校拒绝：在线设备已满 E2620";
  if(fields.Contains("E2532"))return "认证间隔过短 E2532";
  if(fields.Contains("E2833"))return "需重新获取网络地址 E2833";
  if(fields.Contains("E2806"))return "学校拒绝：套餐不匹配 E2806";
  if(fields.Contains("user_must_modify_password"))return "学校拒绝：需要先修改密码";
  if(fields.Contains("ip_already_online_error"))return "学校提示此 IP 已在线";
  if(d.ContainsKey("error")&&Convert.ToString(d["error"])=="ok")return "学校已接受，正在核实在线状态";
  var code=Regex.Match(fields,@"\bE(?!0000)\d{4}\b");
  return code.Success?"学校返回 "+code.Value:"未识别的认证回执，请用可见模式";
 }

 static string Script(Config c){
  var j=new Json();
  return @"(()=>{if(location.origin!=='http://172.19.0.5'||location.pathname!='/srun_portal_pc')return false;
  const get=id=>document.getElementById(id),u=get('username'),p=get('password'),b=get('login-account'),d=get('domain');
  if(!u||!p||!d||d.value!=='@cucc'||!b||b.disabled||!b.getClientRects().length)return false;
  if(get('remember'))get('remember').checked=false;
  u.value="+j.Serialize(c.User)+";p.value="+j.Serialize(c.Password)+";b.click();return true})()";
 }
 async Task<bool> Login(Link l,string url,Config c,Func<bool> allowed){
  if(!loader){CoreWebView2Environment.SetLoaderDllFolderPath(Boot.lib);loader=true;}
  bool show=visibleTest;visibleTest=false;
  using(var host=new Form{Text="校园网登录 · 请查看学校提示",ShowInTaskbar=show,Opacity=show?1:0,Width=1100,Height=720,StartPosition=FormStartPosition.CenterScreen})
  using(var web=new WebView2{Dock=DockStyle.Fill}){
   host.Controls.Add(web);host.Show();
   var env=await CoreWebView2Environment.CreateAsync(null,Path.Combine(Boot.dir,"browser"),new CoreWebView2EnvironmentOptions("--no-proxy-server","zh-CN"));
   var opts=env.CreateCoreWebView2ControllerOptions();opts.IsInPrivateModeEnabled=true;
   await web.EnsureCoreWebView2Async(env,opts);
   var w=web.CoreWebView2;
   w.Settings.IsPasswordAutosaveEnabled=false;w.Settings.IsGeneralAutofillEnabled=false;w.Settings.AreDevToolsEnabled=false;
   w.NewWindowRequested+=(o,e)=>e.Handled=true;
   w.NavigationStarting+=(o,e)=>{if(e.Uri!=url)e.Cancel=true;};
   w.AddWebResourceRequestedFilter("*",CoreWebView2WebResourceContext.All);
   bool sent=false,challenge=false;
   string reply=null;
   w.WebResourceResponseReceived+=async(o,e)=>{
    try{
     if(!e.Request.Uri.StartsWith(Link.root+"/cgi-bin/srun_portal?",StringComparison.Ordinal))return;
     var response=e.Response;
     if(response.StatusCode!=200){reply="认证 HTTP "+response.StatusCode;return;}
     using(var stream=await response.GetContentAsync())
     using(var reader=new StreamReader(stream)){
      char[] buffer=new char[32768];
      int count=await reader.ReadBlockAsync(buffer,0,buffer.Length);
      reply=Decode(new string(buffer,0,count));
     }
    }catch{reply="认证回执无法解析";}
   };
   w.WebResourceRequested+=(o,e)=>{
    string path=new Uri(e.Request.Uri).AbsolutePath;
    if(path=="/cgi-bin/get_challenge")challenge=true;
    if(path=="/cgi-bin/srun_portal")sent=true;
    if(!e.Request.Uri.StartsWith(Link.root+"/",StringComparison.Ordinal))e.Response=env.CreateWebResourceResponse(null,403,"Blocked","");};
   var t=new TaskCompletionSource<bool>();
   w.NavigationCompleted+=(o,e)=>{if(!e.IsSuccess&&!t.Task.IsCompleted)Report("页面加载 "+e.WebErrorStatus);t.TrySetResult(e.IsSuccess);};
   await w.AddScriptToExecuteOnDocumentCreatedAsync("if(location.origin==='http://172.19.0.5'){document.cookie='lang=zh-CN; path=/';}");
   w.Navigate(url);
   if(await Task.WhenAny(t.Task,Task.Delay(16000))!=t.Task||!await t.Task){Report("浏览器加载登录页失败");return false;}
   if(host.IsDisposed){Report("登录窗口已关闭");return false;}
   bool ready=false;
   for(int i=0;i<30;i++){
    await Task.Delay(350);
    if(host.IsDisposed){Report("登录窗口已关闭");return false;}
    if(await w.ExecuteScriptAsync(@"(()=>{const b=document.getElementById('login-account');return !!(b&&window.jQuery&&jQuery._data(b,'events')?.click?.length&&!b.disabled&&b.getClientRects().length)})()")=="true"){ready=true;break;}
   }
   if(!ready){Report("登录按钮未加载完成，未提交");return false;}
   if(host.IsDisposed){Report("登录窗口已关闭");return false;}
   if(!await Task.Run(()=>{var now=Link.Find(c.Mode);return now!=null&&now.key==l.key&&now.ip==l.ip&&now.State()=="not_online_error";})||!allowed()){Report("网络或认证状态变化，取消提交");return false;}
   if(host.IsDisposed){Report("登录窗口已关闭");return false;}
   if(w.Source!=url){Report("网络或认证状态变化，取消提交");return false;}
   if(host.IsDisposed){Report("登录窗口已关闭");return false;}
   if(await w.ExecuteScriptAsync("window.CONFIG && window.CONFIG.ip")!=new Json().Serialize(l.ip)){Report("页面 IP 与所选网卡不符，已取消");return false;}
   if(host.IsDisposed){Report("登录窗口已关闭");return false;}
   if(await w.ExecuteScriptAsync(Script(c))!="true"){Report("登录表单未就绪，未提交");return false;}
   Report("已点击登录，等待学校确认");
   for(int i=0;i<16;i++){
    await Task.Delay(1200);
    if(host.IsDisposed){Report("登录窗口已关闭");return false;}
    if(reply!=null){
     var msg=reply;reply=null;Report(msg);
     if(msg.StartsWith("学校拒绝")){failures=3;if(show)await Task.Delay(4500);return false;}
     if(msg.Contains("E2532")){next=DateTime.UtcNow.AddSeconds(15);return false;}
    }
    if(await Task.Run(()=>l.State())=="ok")return true;
    if(host.IsDisposed){Report("登录窗口已关闭");return false;}
    var reason=await w.ExecuteScriptAsync(@"(()=>{const t=document.body.innerText;if(/密码错误|密码不正确|用户名或密码|帐[号戶]或密码|账号或密码|认证失败|用户不存在/.test(t))return 1;if(/超过最大|在线数量|终端数量|设备数超/.test(t))return 2;return 0;})()");
    if(reason=="1"||reason=="2"){failures=3;Report(reason=="1"?"学校提示认证失败，请核对账号密码":"学校提示在线设备限制");return false;}
   }
   Report(sent?"认证已提交，学校未确认在线":challenge?"学校页面未完成认证准备":"点击后页面未发出认证请求");
   return false;
  }
 }
 public static int Test(){
  foreach(var sample in new[]{"E2531","E2553","E2532","E2620","E2901","E2833","E2806","ok","unknown"})
   Console.WriteLine(Decode("cb("+new Json().Serialize(new {error=sample})+")"));
  var l=Link.Find();Console.WriteLine("Ethernet: "+(l!=null));
  if(l!=null)Console.WriteLine("Portal: "+(l.Page()!=null)+" Auth: "+l.State()+" Internet: "+l.Internet());
  var c=new Config{User="test",Password="dummy"};
  try{Console.WriteLine("DPAPI: "+(Config.Unpack(c.Pack()).Password==c.Password));}catch(Exception e){Console.WriteLine(e.GetType().Name);}
  CoreWebView2Environment.SetLoaderDllFolderPath(Boot.lib);
  Console.WriteLine(CoreWebView2Environment.GetAvailableBrowserVersionString());
  return 0;
 }
}


