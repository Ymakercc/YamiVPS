// Everything that keeps the preview apart from the stable product. Both can be
// installed side by side. Neither accepts the other's package as an upgrade.
internal static class Edition {
#if PREVIEW
    internal const string Version="0.9.0.0",Name="YamiVPS-Preview",Title="YamiVPS 预览版";
    internal const string Workspace="Preview-M90",Lock="YamiVPS.M90",Smoke="--smoke-m87";
    // Windows Script Host opens shortcuts through the ANSI code page. Keep file names in ASCII.
    internal const string Shortcut="YamiVPS Preview.lnk";
    internal const string Release="YamiVPS|preview|x64|preview-m90-workspace1|desktop|";
    internal const int Major=0;
#else
    internal const string Version="1.0.0.0",Name="YamiVPS",Title="YamiVPS";
    internal const string Workspace="Stable",Lock="YamiVPS.M7",Smoke="--smoke";
    internal const string Shortcut="YamiVPS.lnk";
    internal const string Release="YamiVPS|stable|x64|stable-workspace1|desktop|";
    internal const int Major=1;
#endif
}
