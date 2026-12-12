# 测试机上模拟鼠标键盘、截屏（在用户桌面会话里跑，见 scripts/win.sh）。坐标是物理像素。
#   click X Y / rclick X Y / move X Y / type 文字 / combo ctrl+alt+e（tab、esc、enter、del…）/ keys SendKeys写法 / run 程序|参数 / focus 进程名 / sleep 毫秒
#   shot [X Y W H]：截屏到 %TEMP%\lb-shot-N.jpg（不给区域就整屏缩到 1280 宽）
# 多个动作用 ;; 隔开，按顺序执行。
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
Add-Type @'
using System; using System.Runtime.InteropServices;
public class W {
  [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int c);
  [DllImport("user32.dll")] public static extern void keybd_event(byte vk, byte scan, uint f, UIntPtr e);
  delegate bool EnumProc(IntPtr h, IntPtr l);
  [DllImport("user32.dll")] static extern bool EnumWindows(EnumProc f, IntPtr l);
  [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
  [DllImport("user32.dll")] static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] static extern int GetWindowTextLength(IntPtr h);
  [StructLayout(LayoutKind.Sequential)] struct RECT { public int L, T, R, B; }
  // 这些进程里最大的可见、有标题的窗口（微信这类主窗口不登记成 MainWindowHandle）
  public static IntPtr BiggestWindow(uint[] pids) {
    IntPtr best = IntPtr.Zero; long area = 0;
    EnumWindows((h, l) => {
      uint pid; GetWindowThreadProcessId(h, out pid);
      if (Array.IndexOf(pids, pid) < 0 || !IsWindowVisible(h) || GetWindowTextLength(h) == 0) return true;
      RECT r; GetWindowRect(h, out r); long a = (long)(r.R - r.L) * (r.B - r.T);
      if (a > area) { area = a; best = h; }
      return true;
    }, IntPtr.Zero);
    return best;
  }
  [DllImport("user32.dll")] public static extern void mouse_event(uint f, int x, int y, uint d, UIntPtr e);
  [StructLayout(LayoutKind.Sequential)] struct KI { public ushort vk, scan; public uint flags, time; public IntPtr extra; }
  [StructLayout(LayoutKind.Sequential)] struct IN { public uint type; public KI ki; public long pad; }
  [DllImport("user32.dll")] static extern uint SendInput(uint n, IN[] i, int size);
  // 按 Unicode 字符直接发，不经过输入法（中文输入法开着也不会被拼音吃掉）
  // 组合键：按顺序按下各键再倒序松开（不用 SendKeys，免得修饰键状态残留）
  public static void Combo(ushort[] vks) {
    var a = new IN[vks.Length * 2];
    for (int i = 0; i < vks.Length; i++) { a[i].type = 1; a[i].ki.vk = vks[i]; }
    for (int i = 0; i < vks.Length; i++) { var j = vks.Length + i; a[j].type = 1; a[j].ki.vk = vks[vks.Length - 1 - i]; a[j].ki.flags = 2; }
    SendInput((uint)a.Length, a, Marshal.SizeOf(typeof(IN)));
  }
  public static void Type(string s) {
    foreach (char c in s) {
      var a = new IN[2];
      a[0].type = 1; a[0].ki.scan = c; a[0].ki.flags = 4;
      a[1].type = 1; a[1].ki.scan = c; a[1].ki.flags = 4 | 2;
      SendInput(2, a, Marshal.SizeOf(typeof(IN)));
      System.Threading.Thread.Sleep(15);
    }
  }
}
'@
[W]::SetProcessDPIAware() | Out-Null
$n = 0
function Shot([int[]]$r) {
  $b = [System.Windows.Forms.SystemInformation]::VirtualScreen
  $fmt = [System.Drawing.Imaging.PixelFormat]::Format24bppRgb
  $full = New-Object System.Drawing.Bitmap $b.Width, $b.Height, $fmt
  $g = [System.Drawing.Graphics]::FromImage($full)
  $g.CopyFromScreen($b.Left, $b.Top, 0, 0, $full.Size) # 桌面窗口管理器合成后的画面，分层窗口（气泡）也在里面
  if ($r.Count -eq 4) {
    $out = $full.Clone((New-Object System.Drawing.Rectangle $r[0], $r[1], $r[2], $r[3]), $fmt)
  } else {
    $sw = [Math]::Min(1280, $b.Width); $sh = [int]($b.Height * $sw / $b.Width)
    $out = New-Object System.Drawing.Bitmap $sw, $sh, $fmt
    $g2 = [System.Drawing.Graphics]::FromImage($out)
    $g2.InterpolationMode = 'HighQualityBicubic'
    $g2.DrawImage($full, 0, 0, $sw, $sh)
  }
  $script:n++
  $out.Save("$env:TEMP\lb-shot-$script:n.jpg", [System.Drawing.Imaging.ImageFormat]::Jpeg)
}
$text = [IO.File]::ReadAllText("$PSScriptRoot\win-input.txt", [Text.Encoding]::UTF8) # 动作放文件里：计划任务的命令行最长 261 字
foreach ($step in ($text -split ';;')) {
  $step = $step.Trim(); if (!$step) { continue }
  $cmd, $arg = $step -split ' ', 2
  switch ($cmd) {
    'click'  { $x, $y = $arg -split ' '; [W]::SetCursorPos([int]$x, [int]$y); Start-Sleep -m 80; [W]::mouse_event(2,0,0,0,[UIntPtr]::Zero); [W]::mouse_event(4,0,0,0,[UIntPtr]::Zero) }
    'rclick' { $x, $y = $arg -split ' '; [W]::SetCursorPos([int]$x, [int]$y); Start-Sleep -m 80; [W]::mouse_event(8,0,0,0,[UIntPtr]::Zero); [W]::mouse_event(16,0,0,0,[UIntPtr]::Zero) }
    'move'   { $x, $y = $arg -split ' '; [W]::SetCursorPos([int]$x, [int]$y) }
    'type'   { [W]::Type($arg) }
    'combo'  {
      $map = @{ctrl=0x11; alt=0x12; shift=0x10; win=0x5B; tab=0x09; esc=0x1B; enter=0x0D; del=0x2E; back=0x08; left=0x25; right=0x27; home=0x24; end=0x23}
      $vks = foreach ($k in ($arg -split '\+')) { if ($map.ContainsKey($k)) { $map[$k] } else { [int][char]$k.ToUpper() } }
      [W]::Combo([uint16[]]$vks)
    }
    'keys'   { [System.Windows.Forms.SendKeys]::SendWait($arg) }
    'run'    { $exe, $rest = $arg -split '\|', 2; if ($rest) { Start-Process $exe -ArgumentList $rest } else { Start-Process $exe } }
    'focus'  {
      # 把某个程序的主窗口切到前台（先按一下 Alt，系统才允许后台进程切前台）
      $pids = [uint32[]]@(Get-Process $arg -ErrorAction SilentlyContinue | % { $_.Id })
      $h = [W]::BiggestWindow($pids)
      if ($h -ne [IntPtr]::Zero) { [W]::keybd_event(0x12,0,0,[UIntPtr]::Zero); [W]::keybd_event(0x12,0,2,[UIntPtr]::Zero); [W]::ShowWindow($h, 9) | Out-Null; [W]::SetForegroundWindow($h) | Out-Null }
    }
    'sleep'  { Start-Sleep -m ([int]$arg) }
    'shot'   { if ($arg) { Shot ([int[]]($arg -split ' ')) } else { Shot @() } }
  }
  Start-Sleep -m 120
}
Set-Content "$env:TEMP\lb-input.done" $script:n
