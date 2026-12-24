$ErrorActionPreference="Stop"
Set-Location $PSScriptRoot
if(!(Test-Path sdk/lib/net462/Microsoft.Web.WebView2.Core.dll)){
 [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
 Invoke-WebRequest https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/1.0.2903.40/microsoft.web.webview2.1.0.2903.40.nupkg -OutFile wv.zip -UseBasicParsing
 if((Get-FileHash wv.zip).Hash -ne "EF128016DD1E51C59178C827ED5B8AA3322C57AFA8675D930F8109505542AD74"){throw "Hash mismatch"}
 Expand-Archive wv.zip sdk
}
$opts=@('/nologo','/platform:x64','/codepage:65001','/r:System.Security.dll','/r:System.Web.Extensions.dll')
foreach($name in 'Core','WinForms'){
 $file="Microsoft.Web.WebView2.$name.dll"
 $opts+="/r:sdk/lib/net462/$file"
 $opts+="/resource:sdk/lib/net462/$file,$file"
}
$opts+='/resource:sdk/build/native/x64/WebView2Loader.dll,WebView2Loader.dll'
foreach($name in 'LICENSE.txt','NOTICE.txt'){$opts+="/resource:sdk/$name,$name"}
$compiler="$env:windir\Microsoft.NET\Framework64\v4.0.30319\csc.exe"
& $compiler @opts /target:winexe /out:CampusGuard.exe App.cs
if($LASTEXITCODE){throw 'Build failed'}

