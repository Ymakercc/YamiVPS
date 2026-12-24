using System;
using System.Windows.Forms;
using System.IO;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Threading;
using System.Threading.Tasks;
using System.Reflection;
using System.Runtime.InteropServices;

[assembly: AssemblyProduct("YamiVPS")]
[assembly: AssemblyTitle("YamiVPS Setup")]
[assembly: AssemblyFileVersion(Edition.Version)]

static class Entry {
    [DllImport("user32.dll")]static extern bool SetProcessDpiAwarenessContext(IntPtr dpi);
    internal static bool WhenFree(Action operation,Func<bool> retry,bool handoff=false){
        int grace=handoff?4:0;
        for(;;){
            try{operation();return true;}
            catch(InvalidDataException e){
                if(e.Message!="BUSY")throw;
                // Only the child can legitimately overlap its launching parent.
                if(grace>0){grace--;Thread.Sleep(100);continue;}
                if(!retry())return false;
            }
        }
    }
    static bool RetryBusy(){
        return MessageBox.Show("请先关闭当前账户下的 YamiVPS 和其他安装向导，再重试。未提交本次操作。",
            "YamiVPS · 正在使用",MessageBoxButtons.RetryCancel,MessageBoxIcon.Information)==DialogResult.Retry;
    }
    [STAThread] static void Main(string[] args) {
        if(args.Length!=0)return;
        SetProcessDpiAwarenessContext(new IntPtr(-4));
        Application.EnableVisualStyles();
        Application.SetCompatibleTextRenderingDefault(false);
        Product product=null;
        try {
            Layout paths=Layout.Current();
            product=new Product(paths,new Signed(),new CurrentUser());
            // The installed helper is launched while its parent still owns the
            // mutex. Its parent has already reconciled staging directories.
            if(!product.FromHelper)
                if(!WhenFree(product.ReconcileStages,RetryBusy))return;
            if(product.StageWarning)
                MessageBox.Show("有升级暂存文件未通过归属或完整性检查，已保留。请人工核对安装目录，勿手动覆盖工作区。","YamiVPS · 暂存检查",MessageBoxButtons.OK,MessageBoxIcon.Warning);
            if(!product.Interrupted && String.Equals(product.Source,paths.Remove,StringComparison.OrdinalIgnoreCase)) {
                WhenFree(product.Maintenance,RetryBusy);return;
            }
            IDisposable lease=null;
            if(!WhenFree(()=>lease=product.ReserveEntry(),RetryBusy,product.FromHelper))return;
            using(lease)
            using(var wizard=new Wizard(product,lease!=null))Application.Run(wizard);
        } catch(Exception e) {
            var message=e is InvalidDataException && (e.Message=="REGISTRY" || e.Message=="CHANGED" || e.Message=="VERSION")
                ?"安装包与本机安装记录不匹配，已停止操作。请使用安装当前版本时的原始安装包，或从 Windows 已安装的应用进入维护。"
                :e is InvalidDataException && (e.Message=="LOCK" || e.Message=="ACL" || e.Message=="IDENTITY")
                ?"访问权限或文件身份异常。请检查当前账户及安装位置，保留现有文件。"
                :"无法验证维护程序或安装记录。请保留文件，检查签名并关闭正在运行的 YamiVPS。";
            MessageBox.Show(message+(product==null?"":product.RetainedNotice()),"YamiVPS",MessageBoxButtons.OK,MessageBoxIcon.Warning);
        }
    }
}

internal sealed partial class Wizard:Form {
    readonly Product product;
    readonly bool remove;
    bool updating;
    readonly Color accent=Color.FromArgb(102,122,231),muted=Color.FromArgb(50,68,97),line=Color.FromArgb(135,243,250,255);
    readonly Color danger=Color.FromArgb(157,29,51),good=Color.FromArgb(5,86,73);
    readonly Color ink=Color.FromArgb(16,36,63),blue=Color.FromArgb(65,76,190);
    readonly Panel rail=new EdgePanel(),foot=new EdgePanel();
    readonly ContentPanel body=new ContentPanel();
    readonly Button primary=new ActionButton(),back=new ActionButton(),cancel=new ActionButton();
    readonly CheckBox desk=new CheckBox(),confirm=new CheckBox();
    int step;
    int BodyWidth {get{return Math.Max(1,body.Width-Px(32));}}
    bool running,commit,closeRequested;
    volatile bool stop;
    readonly string[] steps;
    Action next,previous;
    internal Wizard(Product p,bool uninstall) {
        product=p;remove=uninstall;
        steps=remove?new[]{"维护选项","执行维护","完成"}:new[]{"安装说明","检查环境","安装选项","安装","完成"};
        Text=Edition.Title+(remove?"   ·   卸载程序":"   ·   安装向导");
        Icon=System.Drawing.Icon.ExtractAssociatedIcon(Application.ExecutablePath);
        StartPosition=FormStartPosition.CenterScreen;
        BackColor=Color.FromArgb(186,206,231);ForeColor=ink;
        Font=new Font("Microsoft YaHei UI",10.5f);
        AutoScaleMode=AutoScaleMode.Dpi;AutoScaleDimensions=new SizeF(96,96);
        if(SystemInformation.HighContrast){
            BackColor=SystemColors.Window;
            ForeColor=ink=muted=blue=good=danger=SystemColors.WindowText;
            line=SystemColors.GrayText;
        }
        InitTitle();
        MinimumSize=new Size(560,410);Size=new Size(844,536);
        rail.BackColor=Color.FromArgb(179,210,235);
        motion.Tick+=Animate;
        foot.Paint+=(s,e)=>PaintSurface(e.Graphics,foot.Left,foot.Top);
        desk.BackColor=confirm.BackColor=Color.Transparent;
        rail.Paint+=PaintRail;
        body.AutoScroll=true;body.WrapContents=false;body.FlowDirection=FlowDirection.TopDown;
        foot.Layout+=(s,e)=>ArrangeActions();
        Controls.AddRange(new Control[]{rail,body,foot});
        foreach(var button in new[]{primary,back,cancel}) {
            button.FlatStyle=FlatStyle.Flat;button.FlatAppearance.BorderColor=Color.FromArgb(91,111,149);button.Cursor=Cursors.Hand;
            button.BackColor=customFrame?Color.FromArgb(197,213,239):SystemColors.Control;
            button.ForeColor=customFrame?ink:SystemColors.ControlText;
            if(!customFrame)button.FlatStyle=FlatStyle.System;
            foot.Controls.Add(button);
        }
        primary.FlatAppearance.BorderSize=0;
        primary.Click+=(s,e)=>{if(next!=null)next();};
        back.Click+=(s,e)=>{if(previous!=null)previous();};
        cancel.Click+=(s,e)=>Close();
        CancelButton=cancel;
        body.TabIndex=0;foot.TabIndex=1;cancel.TabIndex=0;back.TabIndex=1;primary.TabIndex=2;
        confirm.AutoSize=true;confirm.Margin=new Padding(0,Px(6),0,0);confirm.Text="我已确认移除范围，保留本地工作区及备份";
        confirm.CheckedChanged+=(s,e)=>{if(remove && step==0)primary.Enabled=confirm.Checked;};
        desk.Text="同时创建桌面快捷方式";desk.AutoSize=true;desk.Margin=new Padding(0,10,0,12);
        Resize+=(s,e)=>{if(WindowState!=FormWindowState.Minimized)Arrange();};
        DpiChanged+=(s,e)=>Arrange();
        FormClosing+=(s,e)=>{
            if(!running)return;
            e.Cancel=true;closeRequested=true;
            if(!commit){stop=true;cancel.Enabled=false;cancel.Text="正在取消";}
        };
        Shown+=(s,e)=>{Arrange();StartMotion(AllowsMotion());if(remove)cancel.Focus();};
        Arrange();Welcome();
    }
    int Px(int x){return (int)Math.Round(x*DeviceDpi/96.0);}
    void ArrangeActions(){
        int right=foot.Width-Px(rail.Width==ClientSize.Width?24:36);
        foreach(var button in new[]{primary,back,cancel}){
            if(!button.Visible)continue;
            int width=button==primary?Px(remove || step==steps.Length-1?136:116):Px(88);
            button.SetBounds(right-width,Px(12),width,Px(38));
            right-=width+Px(9);
        }
    }
    void Arrange(){
        int w=ClientSize.Width,h=ClientSize.Height;
        ArrangeTitle();
        int bar=TitleHeight;
        bool compact=w<Px(784) || h<Px(480);
        int left=compact?0:Px(218),top=bar+(compact?Px(42):0);
        int pad=compact?Px(24):Px(36);
        rail.SetBounds(0,compact?bar:0,compact?w:left,compact?Px(42):h);
        int actions=Px(compact?62:78);
        foot.SetBounds(left,h-actions,w-left,actions);
        int start=top+Px(compact?12:23);
        body.SetBounds(left+pad,start,Math.Max(1,w-left-2*pad+Px(32)),Math.Max(1,foot.Top-start-Px(6)));
        ArrangeActions();
        foreach(Control item in body.Controls){
            item.MaximumSize=new Size(BodyWidth,0);
            if(item is LocationRow)item.MinimumSize=new Size(BodyWidth,0);
            if(item is InstallSummary)((InstallSummary)item).Fit(BodyWidth);
        }
        UpdateGlass();Invalidate(true);
    }
    void PaintRail(object sender,PaintEventArgs e) {
        PaintStrip(e.Graphics,rail.ClientSize,acrylic,DrawSteps);
    }
    void DrawSteps(Graphics g,bool glass){
        g.SmoothingMode=SmoothingMode.AntiAlias;
        int w=rail.Width,h=rail.Height;
        if(w<=0 || h<=0)return;
        var area=new Rectangle(0,0,w,h);
        bool compact=h==Px(42);
        PaintSurface(g,rail.Left,rail.Top,glass);
        if(customFrame && !SystemInformation.HighContrast){
            using(var wash=new SolidBrush(Color.FromArgb(43,245,252,255)))g.FillRectangle(wash,area);
            using(var edge=new Pen(line)){
                if(compact)g.DrawLine(edge,0,h-1,w,h-1);
                else g.DrawLine(edge,w-1,0,w-1,h);
            }
            if(!compact)PaintRim(g);
        }
        if(compact){
            CaptionText(g,(step+1)+" / "+steps.Length+"     "+steps[step],Font,blue,Px(24),Px(10));
            CaptionText(g,"Windows 11 x64   ·   "+Package.Preview,Font,muted,w-Px(216),Px(10));return;
        }
        var state=g.Save();
        float scale=DeviceDpi/96f;
        g.ScaleTransform(scale,scale);
        DrawMark(g,32,31,32);
        using(var logo=new Font("Segoe UI",20,FontStyle.Bold,GraphicsUnit.Pixel))
            CaptionText(g,"YamiVPS",logo,ink,72,33);
        using(var selected=new Font(Font.FontFamily,15,FontStyle.Bold,GraphicsUnit.Pixel))
        using(var normal=new Font(Font.FontFamily,15,GraphicsUnit.Pixel)){
            float center=125+markerStep*48;
            using(var marker=new Pen(blue,3.5f)){
                marker.StartCap=marker.EndCap=LineCap.Round;
                g.DrawLine(marker,44,center-8,44,center+8);
            }
            for(int i=0;i<steps.Length;i++){
                int y=125+i*48;
                bool active=i==step;
                if(i<step && Math.Abs(markerStep-i)>.45f){
                    using(var tick=new Pen(blue,1.7f))g.DrawLines(tick,new[]{new Point(38,y),new Point(42,y+4),new Point(50,y-5)});
                }
                CaptionText(g,steps[i],active?selected:normal,active?ink:muted,72,y-11);
            }
        }
        using(var info=new Font("Segoe UI",13,GraphicsUnit.Pixel))
            CaptionText(g,"Windows 11 x64   ·   "+Package.Preview,info,muted,34,(int)(h/scale)-56);
        g.Restore(state);
    }
    sealed class InstallSummary:Panel {
        readonly Wizard owner;
        internal InstallSummary(Wizard form){
            owner=form;BackColor=Color.Transparent;
            Margin=Padding.Empty;
            DoubleBuffered=true;
            AccessibleName="安装说明";
        }
        internal void Add(string label,string description,string detail){
            Controls.Add(new Label{Text=label,AutoSize=true,ForeColor=owner.ink,Font=new Font(Font,FontStyle.Bold)});
            Controls.Add(new Label{Text=description,AutoSize=true,UseMnemonic=false,ForeColor=owner.ink});
            Controls.Add(new Label{Text=detail,AutoSize=true,UseMnemonic=false,ForeColor=owner.muted});
        }
        internal void Fit(int width){
            bool compact=owner.rail.Width==owner.ClientSize.Width;
            int x=owner.Px(compact?88:108),y=0;
            int gap=owner.Px(compact?5:20);
            for(int i=0;i<Controls.Count;i+=3){
                var key=Controls[i];
                var value=Controls[i+1];
                var detail=Controls[i+2];
                value.MaximumSize=detail.MaximumSize=new Size(Math.Max(1,width-x),0);
                key.Location=new Point(0,y+gap);
                value.Location=new Point(x,y+gap);
                detail.Location=new Point(x,value.Bottom+owner.Px(compact?1:5));
                y=detail.Bottom+gap;
            }
            Size=new Size(width,y-gap);
            Invalidate();
        }
        protected override void OnPaint(PaintEventArgs e){
            using(var pen=new Pen(owner.line)){
                for(int i=0;i<Controls.Count;i+=3){
                    int y=i==0?0:(Controls[i-1].Bottom+Controls[i].Top)/2;
                    e.Graphics.DrawLine(pen,3,y,Width-3,y);
                }
            }
        }
    }
    Label Row(string text,Color color,float size=10.5f,int gap=10,bool bold=false) {
        var label=new Label{BackColor=Color.Transparent,AutoSize=true,UseMnemonic=false,Text=text,ForeColor=color,
            MaximumSize=new Size(BodyWidth,0),Margin=new Padding(0,0,0,Px(gap)),
            Font=new Font("Microsoft YaHei UI",size,bold?FontStyle.Bold:FontStyle.Regular)};
        body.Controls.Add(label);return label;
    }
    sealed class LocationRow:Label {
        protected override void OnPaintBackground(PaintEventArgs e){
            base.OnPaintBackground(e);
            if(SystemInformation.HighContrast)return;
            e.Graphics.SmoothingMode=SmoothingMode.AntiAlias;
            using(var path=RoundBox(new Rectangle(1,1,Width-3,Height-3),5))
            using(var fill=new SolidBrush(Color.FromArgb(144,249,253,255)))
            using(var edge=new Pen(Color.FromArgb(198,205,215))){
                e.Graphics.FillPath(fill,path);
                e.Graphics.DrawPath(edge,path);
            }
        }
    }
    void LocationBox(string title,string path){
        Row(title,ForeColor,11,8,true);
        var value=new LocationRow{
            BackColor=Color.Transparent,AutoSize=true,Text=path,UseMnemonic=false,AccessibleName=title,
            ForeColor=ink,Padding=new Padding(Px(14),Px(12),Px(14),Px(12)),
            Font=new Font("Consolas",10.5f),Margin=new Padding(0,0,0,Px(13)),
            MinimumSize=new Size(BodyWidth,0),MaximumSize=new Size(BodyWidth,0)
        };
        body.Controls.Add(value);
    }
    void Page(int index,string title,string button,Action advance,Action prev=null) {
        bool changed=step!=index;
        step=index;if(changed)StartMotion(AllowsMotion());rail.Invalidate();
        body.Controls.Remove(desk);body.Controls.Remove(confirm);
        cancel.Visible=true;AccessibleName=title;
        if(IsHandleCreated)AccessibilityNotifyClients(AccessibleEvents.NameChange,-1);
        while(body.Controls.Count!=0)body.Controls[0].Dispose();
        body.AutoScrollPosition=Point.Empty;
        next=advance;previous=prev;
        primary.Text=button;primary.Enabled=advance!=null;primary.Visible=button!="";
        if(customFrame){
            primary.BackColor=remove && !updating && index==0?danger:blue;
            primary.ForeColor=Color.White;
        }
        back.Visible=prev!=null;back.Text="上一步";
        cancel.Enabled=true;cancel.Text="取消";
        ArrangeActions();
        Row(title,ForeColor,19,12,true);
    }
    internal void Welcome() {
        if(remove && product.Interrupted){
            updating=true;Text=Edition.Title+" · 恢复";
            Page(0,"检测到未完成的升级","核验并恢复",()=>ApplyUpdate(null));
            Row("已独占维护工作区。将核对程序、数据快照、收据和快捷方式。",muted);
            Row("已提交的升级只核对结果。未提交的升级将尝试恢复上一版，无法核对时保留材料并阻止启动。",ink);
            cancel.Focus();return;
        }
        if(remove) {
            updating=false;Text=Edition.Title+" · 维护";
            Page(0,"维护 "+Edition.Title,"卸载并保留数据",()=>Run(true));
            primary.Enabled=false;confirm.Checked=false;
            var update=new Button{AutoSize=true,Text="选择本地升级包…",FlatStyle=FlatStyle.Flat,
                ForeColor=ink,BackColor=Color.Transparent,Margin=new Padding(0,0,0,Px(16))};
            update.FlatAppearance.BorderColor=muted;
            update.Click+=(s,e)=>SelectUpgrade();
            body.Controls.Add(update);
            Row("卸载并保留数据",ink,11,6,true);
            Row(product.FromHelper?"系统卸载将保留正在运行的维护副本。若要一并清理，请关闭此窗口并打开原安装包。":
                "将移除已核验的程序、快捷方式、卸载登记和维护副本。你打开的安装包会保留。",muted,10.5f,8);
            Row("加密工作区、历史记录、备份、密钥和旧版数据都会保留。",good,10.5f,16);
            LocationBox("保留数据的位置",product.Paths.Data);
            Row("维护窗口关闭前无法启动桌面程序。卸载不会连接服务器或更改系统服务。",muted);
            body.Controls.Add(confirm);
            cancel.Focus();return;
        }
        Page(0,"安装 "+Edition.Title,"检查环境",Check);
        Row("先检查安装包签名和系统环境，再确认安装选项。",muted,11.25f,16);
        var summary=new InstallSummary(this){Font=new Font(Font.FontFamily,11.25f)};
        body.Controls.Add(summary);
        summary.Add("安装范围","仅为当前用户安装，无需管理员权限。","创建开始菜单快捷方式，不设置开机启动。");
        summary.Add("旧版数据","保留其他版本的工作区，此版本使用独立目录。","安装时不读取旧档案，也不连接 VPS。");
        summary.Add("首次启动","工作区默认锁定，使用 Windows Hello 解锁。","安装向导不收集密码或 PIN。");
        summary.Fit(BodyWidth);
    }
    async void SelectUpgrade(){
        if(running)return;
        string file;
        using(var picker=new OpenFileDialog{Filter="YamiVPS 安装包 (*.exe)|*.exe",CheckFileExists=true,
            Multiselect=false,RestoreDirectory=true,DereferenceLinks=false}){
            if(picker.ShowDialog(this)!=DialogResult.OK)return;
            file=picker.FileName;
        }
        updating=true;Text=Edition.Title+" · 升级";running=true;commit=false;stop=false;
        Page(0,"核验升级包","核验中",null);
        Row("正在核对已安装程序、发布者、版本及载荷摘要。",muted);
        try{
            var release=await Task.Run(()=>product.PreviewUpdate(file));
            if(closeRequested)return;
            Page(0,"确认升级","升级",()=>ApplyUpdate(release),Welcome);
            Row(Product.Version+"  →  "+release.Version,ink,13,12,true);
            Row("发布者    "+product.Publisher,muted);
            Row("安装包 SHA-256    "+release.SetupHash,muted,9.5f);
            Row("桌面程序 SHA-256    "+release.AppHash,muted,9.5f);
            Row("保留程序、收据、工作区和历史的恢复集。仅支持数据格式兼容的升级。",ink);
            cancel.Focus();
        }catch(Exception e){Fail(e);}
        finally{running=false;if(closeRequested)Close();}
    }
    async void ApplyUpdate(Release candidate){
        if(running)return;
        running=true;stop=false;commit=candidate==null;
        Page(1,commit?"正在核验恢复材料":"正在升级","",null);
        cancel.Enabled=!commit;
        var status=Row("核验安装状态和数据库…",ink);
        var hint=Row(commit?"请等待核验完成。":"切换前可以取消。",muted);
        string[] steps={"安装包已验证","已回读快照","旧版已保留","新版已就位","正在更新登记","登记已完成","锁定自检已通过","已提交，正在核对"};
        try{
            bool current=await Task.Run(()=>{
                if(candidate==null)return product.Recover();
                product.Upgrade(candidate,i=>Invoke((Action)(()=>{
                    status.Text=steps[i-1];
                    if(i==2 && !stop){commit=true;cancel.Enabled=false;hint.Text="请等待切换或回退完成。";}
                })),()=>stop);
                return true;
            });
            Page(2,current?"升级完成":"已恢复上一版本","关闭",Close);cancel.Visible=false;
            Row("已核对程序、工作区、历史和安装登记。下次打开时需要重新解锁。",good);
            if(current)RetirementNotice();
        }catch(Exception e){Fail(e);}
        finally{running=false;if(closeRequested)Close();}
    }
    async void Check() {
        Page(1,"检查安装环境","检查中",null);
        Row("正在核对发布者、安装位置、可用空间和 WebView2。",muted);
        running=true;commit=false;stop=false;
        try {
            bool desktop=desk.Checked;
            await Task.Run(()=>{using(product.Paths.Enter())product.Check(desktop);});
            if(closeRequested)return;
            Page(1,"安装环境已就绪","下一步",Options,Welcome);
            Row("已验证发布者    "+product.Publisher,good);
            Row("可用空间满足要求    ·    WebView2 已检测到",good);
            Row("验证时间    "+DateTime.Now.ToString("yyyy-MM-dd HH:mm:ss"),muted);
            Row("安装包 SHA-256    "+product.SelfHash,muted,9.5f);
            Row("桌面程序 SHA-256    "+Package.Hash,muted,9.5f);
            Row(File.Exists(Path.Combine(Environment.SystemDirectory,"OpenSSH","ssh.exe"))?
               "已检测到 OpenSSH。":"未检测到 OpenSSH，连接功能需要此组件。",muted);
            Row("解锁需要 Windows Hello。连接前请在应用内检查 SSH Agent。",muted);
        } catch(Exception e){Fail(e);}
        finally {running=false;if(closeRequested)Close();}
    }
    internal void Options() {
        Page(2,"确认安装选项","开始安装",()=>Run(false),Check);
        Row("安装范围为当前 Windows 用户。",muted,11,22);
        LocationBox("程序位置",product.Paths.Root);
        Row("所需空间约 "+Math.Ceiling(product.Required/1048576.0)+" MiB，已计入安全余量。",muted,10,18);
        Row("✓   在开始菜单创建快捷方式（必选）",good,10.5f,3);
        body.Controls.Add(desk);
        Row("不会修改 SSH Agent、网络代理、防火墙、开机启动项或已有服务器。",muted);
    }
    async void Run(bool uninstall) {
        if(uninstall && !confirm.Checked)return;
        bool desktop=desk.Checked;
        running=true;commit=uninstall;stop=false;
        Page(uninstall?1:3,uninstall?"正在卸载":"正在安装","",null);
        var status=Row("正在复核文件和安装记录…",ForeColor);
        var hint=Row(uninstall?"请等待移除完成。":"暂存期间可以取消。",muted);
        cancel.Enabled=!uninstall;
        string[] states={"已复核安装条件","已核对程序签名和摘要","程序已就位","锁定自检已通过","快捷方式和卸载项已核实"};
        try {
            await Task.Run(()=>{
                if(uninstall){product.Uninstall();return;}
                product.Install(desktop,i=>Invoke((Action)(()=>{
                    status.Text=i+" / 5     "+states[i-1];
                    if(i==2 && !stop){commit=true;cancel.Enabled=false;hint.Text="正在提交更改，完成或回退后才能关闭。";}
                })),()=>stop);
            });
            Page(steps.Length-1,uninstall?"卸载完成":"安装完成",uninstall?"关闭":"打开 "+Edition.Title,()=>{
                if(!uninstall)try{product.Launch();}catch(Exception e){Fail(e);return;}
                Close();
            });
            cancel.Text="关闭";cancel.Visible=!uninstall;
            if(uninstall) {
                Row("工作区、历史和备份已保留。",good);
                Row(product.Paths.Data,muted);
                if(product.Residue)Row("以下位置保留了未移除的文件，请检查。\n"+String.Join("\n",product.Remaining),danger);
                if(product.HelperRetained || product.OtherRetained)RetirementNotice();
                else Row("维护副本清理完成。",good);
            } else {
                RetirementNotice();
                Row("锁定页自检通过。应用将在你选择打开后启动。",good);
                LocationBox("程序位置",product.Paths.App);
                Row(desktop?"已创建开始菜单与桌面快捷方式。":"已创建开始菜单快捷方式。",ForeColor);
            }
        } catch(Exception e){Fail(e);}
        finally {running=false;commit=false;if(closeRequested)Close();}
    }
    void RetirementNotice(){
        if(product.OtherRetained)Row("另有旧版维护记录未能核实或处理，已保留原件。",muted);
        if(!product.HelperRetained)return;
        Row(product.HelperDeferred?"当前维护副本仍在运行。下次安装或维护时将再次核验，若不再安装则继续保留。":"未能核实或移除维护副本，请保留原件并检查程序目录。",muted);
        Row(product.HelperDeferred?product.Paths.Helper:Path.GetDirectoryName(product.Paths.Helper),muted,9.5f);
    }
    internal void Fail(Exception e) {
        string code=e is InvalidDataException?e.Message:"IO";
        if(code==Trust.SignatureError)code="SIGNATURE";
        if(code==Trust.TimestampError)code="TIMESTAMP";
        string message;
        switch(code) {
            case "STAGE":message="暂存文件无法安全清理，已保留。请退出后使用原维护程序重新核验。";break;
            case "DATA":message="无法核对工作区或历史。请退出应用，保留数据库及日志后再检查。";break;
            case "REVERTED":message="升级未完成。已核对并恢复上一版程序、数据和安装登记。";break;
            case "RECOVERY":message="恢复材料或卸载登记不完整，已阻止启动。请保留文件和登记，勿手动删除或覆盖。";break;
            case "TIMESTAMP":message=Trust.TimestampError;break;
            case "SIGNATURE":message="无法验证发布者。请获取带有受信任签名的正式安装包。";break;
            case "WEBVIEW":message="请从 Microsoft 官方网站获取 WebView2 Runtime 后重试。";break;
            case "WINDOWS":message="此版本需要 Windows 11 x64。";break;
            case "BUSY":message="请关闭当前账户下的 YamiVPS 和其他安装向导后重试。";break;
            case "OCCUPIED":message="发现同名程序、快捷方式或卸载项。已停止覆盖。";break;
            case "DESKTOP":message="桌面已有同名快捷方式。原件已保留，请取消桌面选项。";break;
            case "SPACE":message="目标磁盘可用空间不足，请释放空间。";break;
            case "SMOKE":message="锁定页自检未通过，请检查 WebView2。";break;
            case "LOCK":case "ACL":case "PATH":case "IDENTITY":message="目录权限、文件身份或路径不安全。请检查安装位置。";break;
            case "CHANGED":case "REGISTRY":case "PAYLOAD":case "LINK":case "VERSION":message="文件或安装记录无法核实。请保留现场并检查来源。";break;
            default:code="IO";message="操作未能完成。请检查文件占用、签名和权限。";break;
        }
        if(updating){
            if(product.Interrupted){code="RECOVERY";message="已阻止启动。请保留恢复材料，使用升级前的可信维护程序核验。";}
            Page(step,code=="REVERTED"?"已回退":"未完成升级","关闭",Close);
            Row(code,code=="REVERTED"?ink:danger);Row(message,ink);
            cancel.Visible=false;return;
        }
        bool retry=!remove && (code=="BUSY" || code=="SPACE" || code=="WEBVIEW");
        bool options=code=="DESKTOP" && !remove;
        Page(step,remove?"未完成卸载":"未完成安装",options?"返回选项":retry?"重新检查":"退出",options?(Action)Options:retry?(Action)Check:Close);
        Row("已停止    ·    "+code,danger,11,12,true);
        Row(message+(remove?product.RetainedNotice():""),ForeColor);
        Row("阶段    "+steps[step],muted);
        Row(step==4?"请通过开始菜单检查应用。":product.Residue || remove?"请检查残留文件及卸载入口，工作区和备份仍保留。":"未向系统提交安装。工作区及旧版数据保持原样。",muted);
        cancel.Text="关闭";cancel.Visible=retry || options;
    }
}
