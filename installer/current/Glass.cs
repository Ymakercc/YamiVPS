using System;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Drawing.Imaging;
using System.Drawing.Text;
using System.Runtime.InteropServices;
using System.Windows.Forms;

internal sealed partial class Wizard {
    [StructLayout(LayoutKind.Sequential)]
    struct Margins {public int Left,Right,Top,Bottom;}
    [StructLayout(LayoutKind.Sequential)]
    struct BitmapHeader {
        public int Size,Width,Height;
        public ushort Planes,Bits;
        public int Compression,Length,XResolution,YResolution,Colors,Important;
    }
    [DllImport("dwmapi.dll")]static extern int DwmExtendFrameIntoClientArea(IntPtr hwnd,ref Margins margins);
    [DllImport("gdi32.dll")]static extern int SetDIBitsToDevice(IntPtr dc,int x,int y,int w,int h,int sx,int sy,
        int first,int rows,IntPtr data,ref BitmapHeader header,int usage);
    bool acrylic;
    int lastLeft=-1,lastTop=-1;
    void UpdateGlass(){
        if(!customFrame || !IsHandleCreated || WindowState==FormWindowState.Minimized)return;
        bool compact=rail.Width==ClientSize.Width;
        int left=compact?0:rail.Width,top=compact?rail.Bottom:0;
        if(lastLeft==left && lastTop==top)return;
        lastLeft=left;lastTop=top;
        // Windows controls Desktop Acrylic and substitutes its opaque material
        // when effects are disabled. Only the progress rail extends the frame.
        int material=SystemInformation.HighContrast?1:3;
        var ext=new Margins{Left=left,Top=top};
        acrylic=DwmSetWindowAttribute(Handle,38,ref material,4)==0 && material==3 &&
            DwmExtendFrameIntoClientArea(Handle,ref ext)==0;
        if(!acrylic){
            var none=new Margins();
            DwmExtendFrameIntoClientArea(Handle,ref none);
        }
        foreach(var button in caption)button.Glass=acrylic;
        Invalidate(true);
    }
    static void PaintStrip(Graphics target,Size size,bool glass,Action<Graphics,bool> draw) {
        if(size.Width<1 || size.Height<1)return;
        if(!glass){draw(target,false);return;}
        // Preserve premultiplied alpha on the DWM surface. Ordinary GDI text
        // would clear alpha. No sampling of windows or wallpaper is needed.
        using(var image=new Bitmap(size.Width,size.Height,PixelFormat.Format32bppPArgb)){
            image.SetResolution(target.DpiX,target.DpiY);
            using(var g=Graphics.FromImage(image)){
                g.SetClip(new Rectangle(Point.Empty,size));
                g.TextRenderingHint=TextRenderingHint.AntiAliasGridFit;
                g.SmoothingMode=SmoothingMode.AntiAlias;
                draw(g,true);
            }
            var header=new BitmapHeader{Size=40,Width=size.Width,Height=-size.Height,Planes=1,Bits=32};
            var data=image.LockBits(new Rectangle(Point.Empty,size),ImageLockMode.ReadOnly,image.PixelFormat);
            int rows;
            try {
                IntPtr dc=target.GetHdc();
                try{rows=SetDIBitsToDevice(dc,0,0,size.Width,size.Height,0,0,0,size.Height,data.Scan0,ref header,0);}
                finally{target.ReleaseHdc(dc);}
            } finally {image.UnlockBits(data);}
            if(rows<=0)draw(target,false);
        }
    }
    static void CaptionText(Graphics g,string text,Font font,Color color,int x,int y){
        using(var brush=new SolidBrush(color))
            g.DrawString(text,font,brush,x,y,StringFormat.GenericTypographic);
    }
    static GraphicsPath RoundBox(Rectangle r,int radius){
        var path=new GraphicsPath();
        int d=radius*2;
        path.AddArc(r.Left,r.Top,d,d,180,90);
        path.AddArc(r.Right-d,r.Top,d,d,270,90);
        path.AddArc(r.Right-d,r.Bottom-d,d,d,0,90);
        path.AddArc(r.Left,r.Bottom-d,d,d,90,90);
        path.CloseFigure();
        return path;
    }
    // One continuous optical layer for the whole window. The opaque text
    // surface never depends on wallpaper or on the active DWM material.
    Bitmap surface;
    void CreateSurface(){
        surface=new Bitmap(900,580,PixelFormat.Format32bppPArgb);
        using(var g=Graphics.FromImage(surface)){
            var bounds=new Rectangle(0,0,surface.Width,surface.Height);
            using(var fill=new LinearGradientBrush(bounds,Color.White,Color.White,57f)){
                fill.InterpolationColors=new ColorBlend{
                    Positions=new[]{0f,.33f,.68f,1f},
                    Colors=new[]{Color.FromArgb(198,228,245),Color.FromArgb(170,200,228),
                        Color.FromArgb(187,201,232),Color.FromArgb(154,174,211)}
                };
                g.FillRectangle(fill,bounds);
            }
            // Broad sweeps of light at the edges, without strokes behind text.
            using(var band=new GraphicsPath()){
                band.AddBezier(-45,354,278,657,682,80,969,127);
                for(int radius=84;radius>=6;radius-=6){
                    using(var light=new Pen(Color.FromArgb(7,227,251,255),radius))
                        g.DrawPath(light,band);
                }
            }
            Light(g,160,470,364,150,Color.FromArgb(162,133,232,250));
            Light(g,706,16,370,162,Color.FromArgb(123,219,218,255));
            Light(g,874,226,257,118,Color.FromArgb(138,249,208,255));
            Light(g,520,410,454,154,Color.FromArgb(80,239,243,255));
            Light(g,785,603,358,179,Color.FromArgb(118,169,142,248));
        }
    }
    static void Light(Graphics g,int x,int y,int rx,int ry,Color color){
        using(var shape=new GraphicsPath()){
            shape.AddEllipse(x-rx,y-ry,rx*2,ry*2);
            using(var glow=new PathGradientBrush(shape)){
                glow.CenterColor=color;
                glow.SurroundColors=new[]{Color.FromArgb(0,color)};
                glow.SetSigmaBellShape(1);
                g.FillPath(glow,shape);
            }
        }
    }
    void PaintSurface(Graphics g,int x,int y,bool translucent=false){
        if(!customFrame || SystemInformation.HighContrast){g.Clear(BackColor);return;}
        if(surface==null)CreateSurface();
        var dest=new Rectangle(-x,-y,ClientSize.Width,ClientSize.Height);
        if(dest.Width<1 || dest.Height<1)return;
        // A transparent label asks its parent to paint just its own bounds.
        // Do not rescale the entire window for every label or animation tick.
        var clip=Rectangle.Intersect(dest,Rectangle.Ceiling(g.VisibleClipBounds));
        if(clip.Width<1 || clip.Height<1)return;
        float sx=(float)surface.Width/dest.Width,sy=(float)surface.Height/dest.Height;
        using(var attributes=new ImageAttributes()){
            attributes.SetWrapMode(WrapMode.TileFlipXY);
            if(translucent)attributes.SetColorMatrix(new ColorMatrix{Matrix33=.74f});
            g.DrawImage(surface,clip,(clip.X+x)*sx,(clip.Y+y)*sy,clip.Width*sx,clip.Height*sy,
                GraphicsUnit.Pixel,attributes);
        }
    }
    protected override void OnPaintBackground(PaintEventArgs e){
        PaintSurface(e.Graphics,0,0);
    }
    sealed class ContentPanel:FlowLayoutPanel {
        internal ContentPanel(){DoubleBuffered=true;}
        protected override void OnPaintBackground(PaintEventArgs e){
            ((Wizard)Parent).PaintSurface(e.Graphics,Left,Top);
        }
    }

    const int ClientAreaAnimation=0x1042;
    [DllImport("user32.dll",EntryPoint="SystemParametersInfoW")]
    static extern bool ReadAnimationSetting(int action,int param,out int value,int flags);
    readonly Timer motion=new Timer{Interval=16};
    readonly System.Diagnostics.Stopwatch elapsed=new System.Diagnostics.Stopwatch();
    float markerStep,fromStep,lightPhase=1;
    static bool AllowsMotion(){
        int enabled;
        return !SystemInformation.HighContrast && ReadAnimationSetting(ClientAreaAnimation,0,out enabled,0) && enabled!=0;
    }
    void StartMotion(bool animate){
        fromStep=markerStep;
        if(!Visible || !animate || WindowState==FormWindowState.Minimized){
            EndMotion();return;
        }
        lightPhase=0;
        elapsed.Restart();
        motion.Start();
    }
    void EndMotion(){
        motion.Stop();elapsed.Stop();
        markerStep=step;lightPhase=1;
        if(!IsDisposed && IsHandleCreated){rail.Invalidate();Invalidate(new Rectangle(0,0,ClientSize.Width,Px(5)));}
    }
    void Animate(object sender,EventArgs e){
        if(!Visible || WindowState==FormWindowState.Minimized || elapsed.ElapsedMilliseconds>=850){
            EndMotion();return;
        }
        bool moving=markerStep!=step;
        float t=Math.Min(1,elapsed.ElapsedMilliseconds/190f);
        markerStep=fromStep+(step-fromStep)*(1-(1-t)*(1-t)*(1-t));
        lightPhase=Math.Min(1,elapsed.ElapsedMilliseconds/850f);
        if(moving)rail.Invalidate();
        else if(rail.Top==0 && lightPhase<.55f)rail.Invalidate(new Rectangle(0,0,rail.Width,Px(5)));
        Invalidate(new Rectangle(0,0,ClientSize.Width,Px(5)));
    }
    void PaintRim(Graphics g){
        if(!customFrame || SystemInformation.HighContrast || ClientSize.Width<2)return;
        int w=ClientSize.Width,h=Px(3);
        var strip=new Rectangle(0,0,w,h);
        using(var color=new LinearGradientBrush(strip,Color.FromArgb(86,199,239),Color.FromArgb(133,107,246),0f))
            g.FillRectangle(color,strip);
        if(lightPhase>=1)return;
        int span=Math.Max(2,w/4),x=(int)((w+span*2)*lightPhase)-span;
        var streak=new Rectangle(x-span,0,span*2,h);
        using(var light=new LinearGradientBrush(streak,Color.FromArgb(0,Color.White),Color.White,0f)){
            light.SetSigmaBellShape(.5f,.94f);
            g.FillRectangle(light,streak);
        }
    }
    protected override void Dispose(bool disposing){
        if(disposing){
            motion.Dispose();
            if(surface!=null){surface.Dispose();surface=null;}
            if(!confirm.IsDisposed)confirm.Dispose();
            if(!desk.IsDisposed)desk.Dispose();
        }
        base.Dispose(disposing);
    }
    sealed class ActionButton:Button {
        bool hover,pressed;
        internal ActionButton(){DoubleBuffered=true;}
        protected override void OnMouseDown(MouseEventArgs e){pressed=e.Button==MouseButtons.Left;Invalidate();base.OnMouseDown(e);}
        protected override void OnMouseUp(MouseEventArgs e){pressed=false;Invalidate();base.OnMouseUp(e);}
        protected override void OnMouseCaptureChanged(EventArgs e){pressed=false;Invalidate();base.OnMouseCaptureChanged(e);}
        protected override void OnMouseEnter(EventArgs e){hover=true;Invalidate();base.OnMouseEnter(e);}
        protected override void OnMouseLeave(EventArgs e){hover=false;Invalidate();base.OnMouseLeave(e);}
        protected override void OnPaint(PaintEventArgs e){
            if(SystemInformation.HighContrast){base.OnPaint(e);return;}
            var g=e.Graphics;
            g.SmoothingMode=SmoothingMode.AntiAlias;
            ((Wizard)Parent.Parent).PaintSurface(g,Parent.Left+Left,Parent.Top+Top);
            var rect=new Rectangle(1,1,Width-3,Height-3);
            if(rect.Width<16 || rect.Height<16)return;
            bool main=FlatAppearance.BorderSize==0;
            Color fill=BackColor;
            if(!Enabled)fill=Color.FromArgb(164,207,218,234);
            else if(hover)fill=main?(pressed?ControlPaint.Dark(fill,.10f):ControlPaint.Light(fill,.15f)):
                pressed?Color.FromArgb(148,194,212,242):Color.FromArgb(178,233,246,255);
            Color border=!Enabled?Color.FromArgb(115,119,137,164):main?fill:FlatAppearance.BorderColor;
            using(var shape=RoundBox(rect,Math.Max(4,Height/6)))
            using(var brush=new SolidBrush(fill))
            using(var edge=new Pen(border)){
                g.FillPath(brush,shape);
                g.DrawPath(edge,shape);
            }
            if(Focused && ShowFocusCues){
                using(var focus=RoundBox(Rectangle.Inflate(rect,-3,-3),Math.Max(2,Height/7-2)))
                using(var pen=new Pen(main?Color.White:ForeColor))g.DrawPath(pen,focus);
            }
            TextRenderer.DrawText(g,Text,Font,rect,Enabled?ForeColor:Color.FromArgb(71,85,111),
                TextFormatFlags.HorizontalCenter|TextFormatFlags.VerticalCenter);
        }
    }
}
