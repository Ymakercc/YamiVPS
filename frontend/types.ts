import preview from '../installer/current/preview.txt?raw'

export const preview87=import.meta.env.VITE_YAMI_M87==='1'
export const currentBuild=import.meta.env.VITE_YAMI_M73==='1'
export const buildLabel=preview87?'M9.0':currentBuild?preview.trim():'M6.5.1'

export type Observed=Pick<Host,'ID'|'Name'|'Address'|'Port'>&{Managed?:boolean}
export type Host={SOCKS:boolean,ProxyPort:number,ID:string,Name:string,Address:string,Port:number,User:string,Identity:string,FilesUser:string,FilesKey:string,Admin:string,AdminKey:string,ServiceAccess:string,ContainerAccess:string,Favorite:boolean,Group:string}
export const hasRootAccount=(h:Host)=>[h.User,h.FilesUser,h.Admin].includes('root')
export const canManage=(h:Host)=>!!h.Admin&&!hasRootAccount(h)
export const legacyRootNotice='root 管理已停用，请在服务器选项中改用独立普通账户和密钥。'
export type Sample={At:number,CPU:number,Memory:number,Disk:number,Up:number,Down:number,Size:number,Total:number,Uptime:number,System:string}
export type FleetRow={Alerts:number,Level:number,ID:string,Status:string,Connection:number,Extended:boolean,Occupied:boolean,Fresh:boolean,Measuring:boolean,At:number,DiskAt:number,MeasuredAt:number,Latency:number,NextProbe:number,CPU:number,Memory:number,Disk:number,Up:number,Down:number,Swap?:{Total:number,Used:number}|null}
export type DueSummary={Upcoming:number,Overdue:number,Review:number,Notice:string,SaveFailed:boolean}
export type Fleet={Due:DueSummary,AlertCount:number,Locked:boolean,Current:string,At:number,Rows:FleetRow[],Managed?:FleetRow[]|null}
export type RecoveryInfo={Stage:string,Cause:string,ExitCode:number|null,UpstreamClosed:boolean,Truncated:boolean,Sampled:boolean}
export type Tab={Recovery?:RecoveryInfo,RetryNumber?:number,RetryLimit?:number,SlowRetry?:boolean,Failure?:string,LastIssue?:string,Progress:string,Watching:boolean,Token:string,Status:string,Message:string,Next:number,Until:number,Samples:Sample[]|null}
export type Action={Kind:string,Action:string,Target:string,Name?:string,Content?:string,Revision?:string,Ref?:string,Exclusive?:boolean}
export type Shortcut={Disabled?:boolean,ID:string,Name:string,Host:string,Kind:string,Target:string,Lines:number,Level:string,Period:string}
export type Transfer={ID:string,Host:string,Name:string,Size:number,At:number,Upload:boolean}
export type Change={WrittenRevision:string,ID:string,Host:string,At:number,Action:string,Status:string,Target:string,Destination:string}
export type ViewCache={view:string,label:string,text:string,list?:Listing,filter:string}
export type Prefs={Mode?:string,Timeout:number,Heartbeat:number,Retries:number,SlowRetry?:boolean,Idle:number,HistoryDays:number,Font:number,Scrollback:number,Side:number,Tools:number,Split:number,Graph:number,Accent:string}
export const defaults=():Prefs=>({Mode:preview87?'balanced':'',Timeout:10,Heartbeat:20,Retries:5,SlowRetry:false,Idle:preview87?15:5,HistoryDays:30,Font:13,Scrollback:2000,Side:242,Tools:236,Split:50,Graph:86,Accent:'iris'})
export type State={Due:DueSummary,AlertCount:number,Settings:Prefs,Transfers:Transfer[]|null,Changes:Change[]|null,Shortcuts:Shortcut[]|null,Commands:Record<string,string>,Favorites:string[]|null,Locked:boolean,Held?:boolean,Hosts:Host[]|null,Trust:Record<string,string>,Current:string,Tabs:Record<string,Tab>,History:{At:number,Target:string,Action:string,Result:string}[]|null}
export type Entry={Name:string,Directory:boolean,Link:boolean,Mode:string,Bytes:number,Modified:number}
export type Listing={Revision:string,Path:string,Rows:Entry[]|null,Text:string,Truncated:boolean}
export const blank=():Host=>({SOCKS:false,ProxyPort:0,ID:'',Name:'',Group:'',Port:22,Address:'',User:'',Identity:'',FilesUser:'',FilesKey:'',Admin:'',AdminKey:'',ServiceAccess:'',ContainerAccess:'',Favorite:false})
export type PublicIdentity={Fingerprint:string,Algorithm:string,PublicKey:string}
export type Setup={OpenSSH:boolean,Agent:boolean,Detail:string,Keys:PublicIdentity[]}
export type Report={Failure?:string,Ready:boolean,Conflict:boolean,Route:string,Endpoint:string,Fingerprint:string,Checks:{Label:string,Detail:string,OK:boolean}[]}
export const routeName=(h:Host)=>h.SOCKS?'SOCKS5 · 127.0.0.1:'+h.ProxyPort:'直连'
export const bridge=()=> (window as any).go.main.Backend
export const native=()=> (window as any).runtime
export const date=(ms:number)=>new Date(ms).toLocaleString('zh-CN',{hour12:false})
export const bytes=(n:number)=>n<0?'—':n<1024?n.toFixed(0)+' B':n<1048576?(n/1024).toFixed(1)+' KB':n<1073741824?(n/1048576).toFixed(1)+' MB':(n/1073741824).toFixed(1)+' GB'
export const commands=[
 ['health','系统巡检','负载、内存、磁盘与失败服务'],['process','进程管理','按 CPU 占用查看前 30 项'],['disk','磁盘占用','各文件系统使用情况'],['services','服务状态','运行及开机启动状态'],['logs','系统日志','最近 100 条系统日志'],['updates','检查更新','只查看本地软件源索引'],['memory','内存用量','内存与交换空间'],['failed','异常服务','查看失败的系统服务'],['tmux','持久会话','只读查看现有的 yamivps 会话']]
