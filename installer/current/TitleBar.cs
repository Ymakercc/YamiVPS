using System;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Runtime.InteropServices;
using System.Windows.Forms;

// The title bar belongs to this form. Windows still owns moving, sizing,
// maximize/restore, the system menu and the close request.
internal sealed partial class Wizard {
    const int WM_NCCALCSIZE=0x83, WM_NCHITTEST=0x84, WM_SYSCOMMAND=0x112;
    const int SC_MINIMIZE=0xf020, SC_MAXIMIZE=0xf030, SC_RESTORE=0xf120, SC_CLOSE=0xf060;
    const int HTCLIENT=1, HTCAPTION=2, HTSYSMENU=3, HTLEFT=10, HTRIGHT=11, HTTOP=12, HTTOPLEFT=13,
        HTTOPRIGHT=14, HTBOTTOM=15, HTBOTTOMLEFT=16, HTBOTTOMRIGHT=17;
    [DllImport("user32.dll")]static extern IntPtr SendMessage(IntPtr hwnd,int msg,IntPtr wp,IntPtr lp);
    [DllImport("user32.dll")]static extern bool IsZoomed(IntPtr hwnd);
    [DllImport("dwmapi.dll")]static extern int DwmSetWindowAttribute(IntPtr hwnd,int attr,ref int value,int size);
    [StructLayout(LayoutKind.Sequential)]
    struct BoundsRect { public int Left,Top,Right,Bottom; }

    Color titleColor {get{return BackColor;}}
    readonly bool customFrame=!SystemInformation.HighContrast;
    readonly CaptionButton[] caption={new CaptionButton(),new CaptionButton(),new CaptionButton()};
    int TitleHeight {get{return customFrame?Px(46):0;}}
    int BorderSize {get{return customFrame && WindowState!=FormWindowState.Maximized?Px(5):0;}}
    void InitTitle() {
        if(!customFrame)return;
        DoubleBuffered=true;
        ResizeRedraw=true;
        FormBorderStyle=FormBorderStyle.None;
        foreach(var item in caption){
            item.BackColor=titleColor;
            item.Click+=(s,e)=>SendMessage(Handle,WM_SYSCOMMAND,new IntPtr(((CaptionButton)s).Command),IntPtr.Zero);
            Controls.Add(item);
        }
    }
    protected override CreateParams CreateParams {
        get {
            var p=base.CreateParams;
            // WS_CAPTION | WS_THICKFRAME | WS_SYSMENU | WS_MINIMIZEBOX | WS_MAXIMIZEBOX
            if(customFrame)p.Style|=0x00cf0000;
            return p;
        }
    }
    protected override void OnHandleCreated(EventArgs e) {
        base.OnHandleCreated(e);
        if(!customFrame)return;
        int dark=0,rounded=2,border=ColorTranslator.ToWin32(Color.FromArgb(144,175,237));
        DwmSetWindowAttribute(Handle,20,ref dark,4);
        DwmSetWindowAttribute(Handle,33,ref rounded,4);
        DwmSetWindowAttribute(Handle,34,ref border,4);
        lastLeft=-1;UpdateGlass();
    }
    void ArrangeTitle(){
        if(!customFrame)return;
        bool full=WindowState==FormWindowState.Maximized;
        int right=ClientSize.Width-BorderSize;
        for(int i=0;i<caption.Length;i++){
            var b=caption[i];
            b.Command=i==0?SC_MINIMIZE:i==2?SC_CLOSE:full?SC_RESTORE:SC_MAXIMIZE;
            b.AccessibleName=i==0?"最小化":i==2?"关闭":full?"还原":"最大化";
            b.SetBounds(right-Px(46)*(3-i),Px(5),Px(46),TitleHeight-Px(10));
            b.Invalidate();
        }
        Invalidate(new Rectangle(0,0,ClientSize.Width,TitleHeight));
    }
    Size restoredSize;
    int restoredDpi;
    protected override void WndProc(ref Message m){
        // Do not ask DefWindowProc to print a second, classic nonclient frame.
        if(customFrame && m.Msg==0x0317)m.LParam=new IntPtr(m.LParam.ToInt64() & ~2L);
        if(customFrame && m.Msg==WM_SYSCOMMAND){
            int action=unchecked((int)m.WParam.ToInt64())&0xfff0;
            if((action==SC_MAXIMIZE || action==SC_MINIMIZE) && WindowState==FormWindowState.Normal){
                restoredSize=Size;
                restoredDpi=DeviceDpi;
            }
            if(action==SC_RESTORE){
                base.WndProc(ref m);
                // WinForms includes the invisible sizing frame a second time on restore.
                if(WindowState==FormWindowState.Normal && restoredDpi==DeviceDpi && !restoredSize.IsEmpty){
                    Size=restoredSize;
                    restoredSize=Size.Empty;
                }
                return;
            }
        }
        if(customFrame && m.Msg==WM_NCCALCSIZE){
            if(IsZoomed(m.HWnd)){
                // Limit maximized content to the active monitor's work area.
                var r=(BoundsRect)Marshal.PtrToStructure(m.LParam,typeof(BoundsRect));
                var work=Screen.FromRectangle(Rectangle.FromLTRB(r.Left,r.Top,r.Right,r.Bottom)).WorkingArea;
                r.Left=work.Left;r.Top=work.Top;r.Right=work.Right;r.Bottom=work.Bottom;
                Marshal.StructureToPtr(r,m.LParam,false);
            }
            m.Result=IntPtr.Zero;return;
        }
        if(customFrame && m.Msg==WM_NCHITTEST){
            var pt=PointToClient(new Point(unchecked((int)m.LParam.ToInt64())));
            int edge=BorderSize;
            bool left=pt.X<edge,right=pt.X>=ClientSize.Width-edge;
            int hit=HTCLIENT;
            if(pt.Y<edge)hit=left?HTTOPLEFT:right?HTTOPRIGHT:HTTOP;
            else if(pt.Y>=ClientSize.Height-edge)hit=left?HTBOTTOMLEFT:right?HTBOTTOMRIGHT:HTBOTTOM;
            else if(left || right)hit=left?HTLEFT:HTRIGHT;
            else if(pt.Y<TitleHeight && pt.X<caption[0].Left)hit=pt.X<Px(46)?HTSYSMENU:HTCAPTION;
            m.Result=new IntPtr(hit);return;
        }
        base.WndProc(ref m);
        if(m.Msg==0x31e || m.Msg==0x1a || m.Msg==0x31a){
            if(motion.Enabled && !AllowsMotion())EndMotion();
            lastLeft=-1;UpdateGlass();
        }
    }
    protected override void OnPaint(PaintEventArgs e) {
        base.OnPaint(e);
        if(!customFrame)return;
        PaintStrip(e.Graphics,new Size(ClientSize.Width,TitleHeight),acrylic,DrawTitle);
    }
    void DrawTitle(Graphics g,bool glass){
        PaintSurface(g,0,0);PaintRim(g);
        if(rail.Width!=ClientSize.Width)return;
        DrawMark(g,Px(20),Px(9),Px(28));
        using(var logo=new Font("Segoe UI",12,FontStyle.Bold))
            CaptionText(g,"YamiVPS",logo,ForeColor,Px(55),Px(12));
    }
    void DrawMark(Graphics g,int x,int y,int size) {
        // Same three faces as the YamiVPS desktop mark.
        var state=g.Save();
        g.SmoothingMode=SmoothingMode.AntiAlias;
        g.TranslateTransform(x,y);g.ScaleTransform(size/32f,size/32f);
        using(var top=new SolidBrush(accent))
        using(var left=new SolidBrush(Color.FromArgb(77,102,197)))
        using(var right=new SolidBrush(Color.FromArgb(47,78,169))){
            g.FillPolygon(top,new[]{new Point(2,6),new Point(7,3),new Point(16,8),new Point(25,3),new Point(30,6),new Point(16,14)});
            g.FillPolygon(left,new[]{new Point(2,9),new Point(14,16),new Point(14,29),new Point(9,26),new Point(9,19),new Point(2,15)});
            g.FillPolygon(right,new[]{new Point(30,9),new Point(18,16),new Point(18,29),new Point(23,26),new Point(23,19),new Point(30,15)});
        }
        g.Restore(state);
    }
    // Empty parts of the side and bottom panels must not consume edge resizes.
    sealed class EdgePanel:Panel {
        protected override void OnPaintBackground(PaintEventArgs e){}
        protected override void WndProc(ref Message m){
            if(m.Msg==WM_NCHITTEST){m.Result=new IntPtr(-1);return;}
            base.WndProc(ref m);
        }
    }
    sealed class CaptionButton:Button {
        internal int Command;
        internal bool Glass;
        bool hover;
        internal CaptionButton(){
            TabStop=false;
            AccessibleRole=AccessibleRole.PushButton;
            FlatStyle=FlatStyle.Flat;
            FlatAppearance.BorderSize=0;
        }
        protected override void OnMouseEnter(EventArgs e){hover=true;Invalidate();base.OnMouseEnter(e);}
        protected override void OnMouseLeave(EventArgs e){hover=false;Invalidate();base.OnMouseLeave(e);}
        protected override void OnPaint(PaintEventArgs e){
            PaintStrip(e.Graphics,ClientSize,Glass,DrawSymbol);
        }
        void DrawSymbol(Graphics g,bool glass){
            if(hover)g.Clear(Command==SC_CLOSE?Color.FromArgb(196,43,28):Color.FromArgb(219,228,249));
            else ((Wizard)Parent).PaintSurface(g,Left,Top);
            int r=Math.Max(4,Width/9),x=Width/2-r,y=Height/2-r;
            using(var pen=new Pen(hover && Command==SC_CLOSE?Color.White:Color.FromArgb(54,69,99),Math.Max(1,Width/46f))){
                if(Command==SC_MINIMIZE)g.DrawLine(pen,x,y+r,x+2*r,y+r);
                else if(Command==SC_MAXIMIZE)g.DrawRectangle(pen,x,y,2*r,2*r);
                else if(Command==SC_RESTORE){
                    int d=Math.Max(2,r/2);
                    g.DrawRectangle(pen,x,y+d,2*r-d,2*r-d);
                    g.DrawLines(pen,new[]{new Point(x+d,y+d),new Point(x+d,y),new Point(x+2*r,y),new Point(x+2*r,y+2*r-d),new Point(x+2*r-d,y+2*r-d)});
                } else {
                    g.SmoothingMode=SmoothingMode.AntiAlias;
                    g.DrawLine(pen,x,y,x+2*r,y+2*r);
                    g.DrawLine(pen,x+2*r,y,x,y+2*r);
                }
            }
        }
    }
}
