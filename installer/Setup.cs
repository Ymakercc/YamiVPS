using System;
using System.Drawing;
using System.IO;
using System.Reflection;
using System.Threading;
using System.Windows.Forms;
[assembly: AssemblyProduct("YamiVPS Setup")]
[assembly: AssemblyTitle("YamiVPS 安装与维护")]
[assembly: AssemblyFileVersion("6.5.1.0")]
[assembly: System.Runtime.InteropServices.DefaultDllImportSearchPaths(System.Runtime.InteropServices.DllImportSearchPath.System32)]

sealed class Setup : Form
{
    readonly Installer installer;
    readonly TextBox hash=new TextBox();
    readonly Label status=new Label();
    readonly bool local=Package.Pin.Length==0;
    void TextLine(int y,int height,string text,Color color)
    {
        var label=new Label {Text=text,ForeColor=color,AutoEllipsis=true};
        label.SetBounds(24,y,540,height);
        Controls.Add(label);
    }
    void ActionButton(int x,int width,string caption,Action action,bool enabled)
    {
        Button b=new Button {Text=caption,Enabled=enabled,FlatStyle=FlatStyle.Flat,BackColor=Color.FromArgb(44,49,65)};
        b.SetBounds(x,334,width,39);
        b.FlatAppearance.BorderColor=Color.FromArgb(97,108,147);
        b.Click+=delegate {
            Enabled=false;
            try { action(); }
            catch(InvalidDataException e) { status.Text=e.Message; }
            catch { status.Text=File.Exists(Path.Combine(installer.Root,"previous.exe"))?
                "更新中断。请保留 previous.exe 和加密备份，按 M6.5.1 指南恢复。":
                "操作未完成。请退出 M6.5.1，检查目录权限、剩余空间及系统组件后重试。"; }
            finally { Enabled=true; }
        };
        Controls.Add(b);
    }
    bool Ask(string text)
    {
        return MessageBox.Show(text,Text,MessageBoxButtons.YesNo,MessageBoxIcon.Question,
            MessageBoxDefaultButton.Button2)==DialogResult.Yes;
    }
    Setup()
    {
        installer=new Installer(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
            Environment.GetFolderPath(Environment.SpecialFolder.Programs));
        Text="YamiVPS   /   安装与维护";
        StartPosition=FormStartPosition.CenterScreen;
        FormBorderStyle=FormBorderStyle.FixedDialog;
        MaximizeBox=false;
        BackColor=Color.FromArgb(25,28,35);
        ForeColor=Color.WhiteSmoke;
        Font=new Font("Microsoft YaHei UI",10);
        AutoScaleMode=AutoScaleMode.Dpi;
        AutoScaleDimensions=new SizeF(96,96);
        ClientSize=new Size(590,460);
        Color dim=Color.FromArgb(193,200,221);
        TextLine(22,30,"YamiVPS     /     M6.5.1     ·     Windows x64     ·     当前用户",Color.FromArgb(169,180,255));
        TextLine(61,53,local?"未签名的本机测试版。仅在已核对来源和校验值后安装。\n此包禁止升级，请保留本安装程序用于卸载。":
            "使用固定发布证书校验更新。请保留本程序用于升级和卸载。",local?Color.PeachPuff:Color.LightGreen);
        TextLine(120,53,"安装位置    "+installer.App,dim);
        TextLine(174,68,"安装时检查 WebView2 启动并创建开始菜单快捷方式。\n登录需要 Windows Hello。连接前请检查 OpenSSH 和系统密钥代理。\n卸载会保留工作区、备份及系统密钥。",dim);
        TextLine(256,26,"手动升级   /   从独立渠道获取的新版本 SHA-256",dim);
        hash.SetBounds(24,284,542,31);
        hash.Enabled=!local;
        hash.MaxLength=128;
        hash.BackColor=Color.FromArgb(17,19,25);
        hash.ForeColor=ForeColor;
        Controls.Add(hash);
        ActionButton(24,160,"安装 M6.5.1",delegate {
            if(!Ask("安装到当前用户目录并创建开始菜单快捷方式？")) return;
            installer.Install();
            status.Text="已通过启动自检。请在开始菜单打开 YamiVPS M6。";
        },true);
        ActionButton(196,198,"选择文件并检查升级",delegate {
            using(var picker=new OpenFileDialog {Filter="YamiVPS 桌面程序|*.exe",RestoreDirectory=true}) {
                if(picker.ShowDialog(this)!=DialogResult.OK) return;
                bool accepted=false;
                installer.Upgrade(picker.FileName,hash.Text.Trim(),delegate(Version from,Version to){
                    return accepted=Ask("已验证签名、发布者和校验值。\n从 "+from+" 升级到 "+to+" 并备份现有加密工作区？");
                });
                status.Text=accepted?"升级和启动自检已完成。":"操作已取消。";
            }
        },!local);
        ActionButton(406,160,"卸载并保留数据",delegate {
            if(!Ask("删除已安装的程序和原快捷方式？本机数据将保留。")) return;
            status.Text=installer.Remove()?"程序已卸载，已保留变动过的快捷方式和本机数据。":"已卸载，已保留本机数据。";
        },true);
        status.SetBounds(24,394,542,58);
        status.Text="请先退出 M6.5.1。不会重启电脑，也不会更改系统服务。";
        status.ForeColor=Color.LightSteelBlue;
        Controls.Add(status);
    }
    [STAThread]
    static void Main()
    {
        Application.EnableVisualStyles();
        Application.SetCompatibleTextRenderingDefault(false);
        bool created;
        using(var mutex=new Mutex(true,@"Local\YamiVPS.M6.5.Setup",out created)) {
            if(!created) { MessageBox.Show("已有安装程序正在运行。"); return; }
            try {
                if(Package.Pin.Length!=0)
                    using(var self=File.OpenRead(Application.ExecutablePath)) Trust.CheckPublisher(self);
                Application.Run(new Setup());
            } catch { MessageBox.Show("安装程序无法启动，请检查系统环境和发布签名。"); }
        }
    }
}
