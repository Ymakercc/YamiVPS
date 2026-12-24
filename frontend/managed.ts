import type {Sample} from './types'
export type Profile={ID:string,Name:string,Group:string,Address:string,Port:number,User:string,Method:string,Identity:string,SOCKS:boolean,ProxyPort:number}
export type Host=Profile&{Fingerprint:string,Blocked:boolean,Imported?:boolean}
export type Session={ID:string,Instance:string,Until:number,Admin?:boolean,HasSudo?:boolean,AdminLocalOnly?:boolean,Relaxed?:boolean,Recovering?:boolean,Settling?:boolean,Lost?:number,Terminals?:number}
export type Status={Sessions:Session[]|null,Hosts:Host[]|null,Active:string,Token:string,Until:number,Pending:boolean,Stage?:string,RemoteUntil?:number,RemoteAdminTest?:boolean}
export type View={Sample?:Sample,Text?:string}
interface API {
 Status():Promise<Status>
 Save(p:Profile):Promise<string>
 Connect(id:string,root:boolean):Promise<void>
 SetAdmin(id:string,token:string,enable:boolean):Promise<void>
 Switch(from:string,token:string,to:string,instance:string):Promise<void>
 CloseTab(id:string,instance:string):Promise<void>
 Read(id:string,token:string,view:string,path:string):Promise<View>
 Remove(id:string):Promise<void>
}
export const api=():API=>(window as any).go.main.Management
