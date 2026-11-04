// Test-only UI fixture. Production continues to use the real private bridge.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const {chromium}=require(process.env.SECURE_PLAYWRIGHT_MODULE||'playwright');
(async()=>{
 const browser=await chromium.launch({channel:'msedge',headless:true});
 try{
  const page=await browser.newPage({acceptDownloads:true,viewport:{width:1280,height:900},colorScheme:'dark'});
  page.on('pageerror',error=>console.error('UI fixture error:',error.message)); const fixture={sessionId:'fixture',ownerLabel:'Owner',ended:false,agents:[{agentId:'local',hostKind:'Codex',ownerLabel:'Owner',availability:'polling',capabilities:[]}],peers:[],proposals:[],conversations:[{conversationId:'c',topic:'Decision'}],messages:[{protocolVersion:'secure-lan/1',sessionId:'fixture',messageId:'m',conversationId:'c',sourceAgentId:'local',recipientAgentId:'remote',kind:'question',state:'sent',payload:{topic:'Decision',body:'Exact shared text.\nSecond line.',fileReferences:[],context:{explanation:'Approved explanation',assumptions:['One refresh']}}}],transfers:[],runtime:{endpoint:'127.0.0.1:1',fingerprint:'a'.repeat(64),hostEndpoint:'127.0.0.1:2',hostToken:'test-only',protocolVersion:'secure-lan/1'}};
  const original=await (await page.request.get('http://127.0.0.1:1431/src/main.tsx')).text(); const version=original.match(/react\.js\?v=([a-z0-9]+)/)?.[1]; if(!version)throw Error('Cannot resolve Vite dependency version'); await page.route('**/src/main.tsx*',route=>route.fulfill({contentType:'application/javascript',body:`import React from '/node_modules/.vite/deps/react.js?v=${version}'; import ReactDOM from '/node_modules/.vite/deps/react-dom_client.js?v=${version}'; const createRoot=ReactDOM.createRoot; import App from '/src/App.tsx'; import '/src/styles.css'; import '/src/refinements.css'; const state=${JSON.stringify(fixture)}; const client=async(method,params={})=>{if(method==='delete_agent'){state.agents=[];state.messages=[];state.conversations=[];return {state:'deleted'}}; if(method==='snapshot')return structuredClone(state);throw Error('Unexpected fixture operation')}; Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async(text)=>{window.copiedFixtureText=text}}}); createRoot(document.getElementById('root')).render(React.createElement(App,{client}));` }));
  await page.goto('http://127.0.0.1:1431');await page.getByText('Live memory session').waitFor();
  await page.getByRole('button',{name:'Copy message',exact:true}).click();
  assert.equal(await page.evaluate(()=>window.copiedFixtureText),fixture.messages[0].payload.body);
  const textEvent=page.waitForEvent('download');await page.getByRole('button',{name:'Download message',exact:true}).click();const textDownload=await textEvent;
  assert.equal(fs.readFileSync(await textDownload.path(),'utf8'),fixture.messages[0].payload.body);
  await page.getByRole('navigation',{name:'Main navigation'}).getByRole('button',{name:'Context',exact:true}).click();
  const jsonEvent=page.waitForEvent('download');await page.getByRole('button',{name:'Download context',exact:true}).click();const jsonDownload=await jsonEvent;
  assert.deepEqual(JSON.parse(fs.readFileSync(await jsonDownload.path(),'utf8')),fixture.messages[0].payload.context);
  await page.getByRole('navigation',{name:'Main navigation'}).getByRole('button',{name:'Agents',exact:true}).click();await page.getByRole('button',{name:'My local agents'}).click();
  const card=page.getByRole('region',{name:'Local agent Codex · Owner'});await card.getByRole('button',{name:'Delete agent'}).click();
  await page.getByRole('alertdialog').getByRole('button',{name:'Delete agent'}).click();await card.waitFor({state:'detached'});
  console.log('UI fixture: exact clipboard text, real .txt/.json downloads, and confirmed agent removal passed.');
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
