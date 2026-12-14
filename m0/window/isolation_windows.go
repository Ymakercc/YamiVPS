package main

// Local fixtures only. The launch flag is enabled only in the hardened build.
const isolationScript = `(async()=>{
 const root=document.documentElement
 const violations=new Set()
 document.addEventListener('securitypolicyviolation', e=>violations.add(e.effectiveDirective))
 const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms))
 const frame=document.createElement('iframe')
 frame.src='data:text/html,fixture'
 document.body.appendChild(frame)
 const script=document.createElement('script')
 script.textContent='window.inlineFixtureExecuted=true'
 document.head.appendChild(script)
 await fetch('data:text/plain,fixture').catch(()=>{})
 window.open('about:blank','_blank')
 await pause(200)
 const link=document.createElement('a')
 const url=URL.createObjectURL(new Blob(['local M0 test'],{type:'text/plain'}))
 link.href=url;link.download='yamivps-m0-denied-fixture.txt'
 document.body.appendChild(link)
 link.click()
 await pause(450)
 URL.revokeObjectURL(url)
 location.assign('yamivps-m0-unregistered-test:fixture')
 await pause(500)
 const ok=root===document.documentElement && !window.inlineFixtureExecuted &&
  violations.has('frame-src') && violations.has('connect-src') &&
  (violations.has('script-src-elem')||violations.has('script-src')) &&
  !document.getElementById('verify').disabled
 window.runtime.EventsEmit('isolation-result',ok)
})()`
