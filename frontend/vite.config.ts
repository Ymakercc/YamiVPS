import {defineConfig} from 'vite'
import vue from '@vitejs/plugin-vue'
let preview=false
export default defineConfig({plugins:[vue(),{name:'channel',configResolved(config){preview=config.env.VITE_YAMI_M87==='1'},generateBundle(){if(preview)this.emitFile({type:'asset',fileName:'m87.txt',source:'M87'})}}],base:'./',build:{sourcemap:false,rollupOptions:{output:{manualChunks(id){if(id.includes('/node_modules/@xterm/'))return 'terminal'}}}}})
