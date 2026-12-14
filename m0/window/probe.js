const btn=document.getElementById('verify'), statusText=document.getElementById('state')
window.testTerminal = data => {
 const term = new Terminal({rows:24,cols:100,disableStdin:true,theme:{background:'#101217'}})
 term.open(document.getElementById('terminal'))
 term.write(Uint8Array.from(atob(data),ch=>ch.charCodeAt(0)),()=>{
  const ok=Array.from({length:term.buffer.active.length},(_,i)=>i).some(i=>term.buffer.active.getLine(i)?.translateToString(true).includes('中文终端'))
  term.resize(56,3)
  term.scrollToTop()
  btn.disabled=!ok
  statusText.textContent=ok?'已锁定。首次验证请选择取消':'终端测试失败'
  window.runtime.EventsEmit('probe',ok?'rendered':'failed')
 })
}
btn.onclick=async()=>{
 btn.disabled=true
 try {statusText.textContent=await window.go.main.Probe.Verify()}
 catch {statusText.textContent='调用失败，保持锁定'}
 finally {btn.disabled=false}
}
