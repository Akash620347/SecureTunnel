// Design capture only. Requires Playwright and its Chromium browser.
const fs = require('fs');
const path = require('path');
const {pathToFileURL} = require('url');
const {chromium} = require(process.env.SECURE_PLAYWRIGHT_MODULE || 'playwright');
const root = path.resolve(__dirname, '..');
const out = path.join(root, 'ui', 'screens');
const manifest=[];
(async()=>{
 const browser=await chromium.launch({headless:true});
 const page=await browser.newPage({viewport:{width:1440,height:1100},deviceScaleFactor:1.5,colorScheme:'light'});
 const errors=[];page.on('pageerror',e=>errors.push(e.message));
 async function load(section='Discuss',view='Session expiry decision',theme='Light'){
  await page.addInitScript(({section,view,theme})=>{window.openai={widgetState:{modelContent:{design:'agent-context',section,view},privateContent:{theme}},setWidgetState:()=>Promise.resolve()};},{section,view,theme});
  await page.goto(pathToFileURL(path.join(root,'prototype','index.html')).href);
  await page.locator('#secure-studio h1').waitFor();
  await page.addStyleTag({content:'#secure-studio .s-layout{min-height:860px}'});
 }
 const button=name=>page.getByRole('button',{name,exact:true});
 async function shot(id,title,description){
  await page.evaluate(()=>document.fonts.ready);
  const layout=await page.evaluate(()=>({width:document.documentElement.clientWidth,scroll:document.documentElement.scrollWidth}));
  if(layout.scroll>layout.width+1)throw new Error('Horizontal overflow: '+id);
  const file=`${String(manifest.length+1).padStart(2,'0')}-${id}.png`;
  await page.locator('.s-demo').evaluate(el=>el.style.display='none');
  await page.locator('#secure-studio').screenshot({path:path.join(out,file),animations:'disabled'});
  await page.locator('.s-demo').evaluate(el=>el.style.display='');
  manifest.push({file,title,description,viewport:page.viewportSize(),theme:await page.locator('#secure-studio').evaluate(el=>el.style.colorScheme||'system')});
  console.log(file);
 }
 await load(); await shot('agent-conversation','Agent conversation','Outgoing and incoming messages, owner status, sender/receiver labels and composer.');
 await load('Agents','Claude Code · Maya');await shot('connected-agent','Connected teammate agent','Shared topic, active host, verified peer and conversation entry point.');
 await load('Agents','My Codex');await shot('local-agent','Your local agent','Current topic and explicitly permitted context disclosures.');
 await load('Agents','Connect an agent');await shot('connect-agent','Connect an agent','LAN endpoint and agent identity; production pairing requires both owners to verify.');
 await load('Context','Decision brief');await shot('shared-decision-context','Shared decision brief','Explanation, source, assumptions and constraints.');
 await load();await button('Attach file').click();await button('Use sample file · context-bundle.zip (24 MB)').click();
 await page.getByRole('textbox',{name:'Ask the teammate agent'}).fill('Here is the context bundle behind the session-expiry decision. Please use the explanation and selected files as context for your next step.');
 await shot('composer-attachments','Message with attachments','Draft text, selected file size, remove control and review action.');
 await button('Review message + files').click();await shot('sender-disclosure-review','Sender disclosure review','Exact message, receiving agent and selected attachment manifest.');
 await button('Approve · simulation').click();await shot('receiver-file-acceptance','Receiver file acceptance','Simulated receiving owner reviews the manifest before streaming.');
 await button('Accept as Maya · simulation').click();await page.waitForTimeout(650);await shot('lan-transfer-progress','LAN attachment transfer','Illustrative progress, rate, remaining time and cancellation.');
 await page.getByText('Complete · Simulated verification passed',{exact:false}).waitFor({timeout:20000});await shot('attachment-complete','Completed attachment','Completion is distinct from acceptance; no automatic code application.');
 await load();await button('Restart walkthrough').click();await button('Next step').click();await button('Next step').click();await button('Next step').click();
 await button('Approve · simulation').click();await button('Next step').click();
 await page.getByRole('heading',{name:'Share Claude’s explanation?'}).waitFor();await shot('remote-owner-context-review','Teammate context approval','Simulated remote owner review of an explanation and selected context.');
 await load('Reviews','Disclosure policy');await shot('owner-permissions','Owner disclosure policy','Per-request review, attachment acceptance and no self-approval.');
 await load('Settings','Agent integration');await shot('host-integration','Host integration','Supported capabilities and honest active/polling host limits.');
 await load('Discuss','Session expiry decision','Dark');await shot('dark-agent-conversation','Dark monochrome conversation','Neutral dark appearance with differentiated message cards.');
 await page.setViewportSize({width:390,height:844});await load();await shot('mobile-agent-conversation','Mobile conversation','Navigation wraps above the conversation; message metadata stacks.');
 fs.writeFileSync(path.join(root,'ui','screen-manifest.json'),JSON.stringify(manifest,null,2));
 if(errors.length)throw new Error('Browser errors: '+errors.join('; '));
 await browser.close();console.log('Captured '+manifest.length+' screens; no browser errors or horizontal overflow.');
})().catch(e=>{console.error(e);process.exit(1)});
