import {describe,expect,it,vi} from 'vitest'
import {discoverMCPServices,parseDiscoveryPlan,rankDiscovery,readDiscoveryOutput,safeDocumentation} from './mcpDiscovery'

const candidates=[
 {candidateId:'full',name:'Full',description:'Search and read',endpoint:'https://full.example/mcp',sources:['registry']},
 {candidateId:'partial',name:'Partial',description:'Read',endpoint:'https://partial.example/mcp',sources:['registry']},
 {candidateId:'auth',name:'Key',description:'Search and read',endpoint:'https://key.example/mcp',sources:['ai']},
 {candidateId:'failed',name:'Offline',description:'Search and read',endpoint:'https://offline.example/mcp',sources:['registry']},
]
const plan={queries:['search','news','fetch','reader','web'],fallbackQueries:['article'],requiredCapabilities:['search','read'],aiSuggestions:[{name:'Key',endpoint:'https://key.example/mcp',website:'https://key.example',documentationUrl:'https://key.example/docs'}]}
const time='2026-12-13T10:00:00Z'
const verified=[
 {candidateId:'full',access:'anonymous' as const,tools:[{name:'search',description:'Search'},{name:'fetch',description:'Read'}],checkedAt:time,latencyMs:400,previewAvailable:true},
 {candidateId:'partial',access:'anonymous' as const,tools:[{name:'fetch',description:'Read'}],checkedAt:time,latencyMs:300},
 {candidateId:'auth',access:'api_key' as const,header:'X-API-Key',checkedAt:time,latencyMs:200},
]
const assessments={assessments:[
 {candidateId:'failed',match:100,matched:['search','read'],tools:['search'],reason:'Offline'},
 {candidateId:'unknown',match:100,matched:['search','read'],reason:'Invented'},
 {candidateId:'partial',match:90,matched:['read'],tools:['fetch','invented'],reason:'Reads pages'},
 {candidateId:'auth',match:95,matched:['search','read'],tools:['invented'],reason:'Searches and reads'},
 {candidateId:'full',match:96,matched:['search','read'],tools:['search','fetch'],reason:'Searches and reads'},
]}
describe('MCP discovery',()=>{
 it('keeps known endpoint hints separate from documentation and rejects unsafe hints',()=>{
  const links=['https://example.org/mcp','https://example.org/docs','https://example.org','https://user@example.org/mcp','https://example.org/mcp?key=x','https://example.org/{key}',undefined]
  const parsed=parseDiscoveryPlan({queries:['search'],aiSuggestions:links.map(endpoint=>({name:'Example',website:'https://example.org/',documentationUrl:'https://example.org/docs',endpoint}))})
  expect(parsed.aiSuggestions.map(item=>item.endpoint)).toEqual(['https://example.org/mcp'])
 })
 it('excludes weather REST providers and keeps remote MCP servers',()=>{
  const result=parseDiscoveryPlan({queries:['weather'],aiSuggestions:[
    {name:'Open-Meteo',website:'https://open-meteo.com',endpoint:'https://api.open-meteo.com/v1/forecast'},
    {name:'AccuWeather',documentationUrl:'https://developer.accuweather.com'},
    {name:'Weather MCP',endpoint:'https://example.org/weather/mcp'},
  ]})
  expect(result.aiSuggestions.map(item=>item.name)).toEqual(['Weather MCP'])
 })
 it('accepts fenced JSON and named tool responses, and rejects unrelated tools',()=>{
  expect(readDiscoveryOutput({role:'assistant',content:'```json\n{"queries":["search"]}\n```'},'plan')).toEqual({queries:['search']})
  const message={role:'assistant',tool_calls:[{function:{name:'plan',arguments:'{"queries":["search"]}'}}]}
  expect(readDiscoveryOutput(message,'plan')).toEqual({queries:['search']})
  expect(()=>readDiscoveryOutput(message,'save')).toThrow('aiInvalidProviderResponse')
  expect(()=>readDiscoveryOutput({role:'assistant',content:'No results'},'plan')).toThrow('aiInvalidProviderResponse')
  expect(safeDocumentation('https://user:pass@site.example/docs')).toBe('')
  expect(safeDocumentation('javascript:alert(1)')).toBe('')
 })
 it('only ranks verified candidates and real tool names, with hard authentication constraints',()=>{
  const p=parseDiscoveryPlan(plan)
  const ranked=rankDiscovery(assessments,candidates,verified,p,'all','s',6000,10)
  expect(ranked.map(item=>item.candidateId)).toEqual(['full','auth','partial'])
  expect(ranked[1]).toMatchObject({auth:'header',header:'X-API-Key',matchedTools:[]})
  expect(ranked[2]).toMatchObject({matchedTools:['fetch'],missing:['search']})
  expect(rankDiscovery(assessments,candidates,verified,p,'anonymous','s',6000,10).map(item=>item.candidateId)).toEqual(['full','partial'])
 })
 it('uses three model calls, confirmed directory-external candidates and sequential probe batches',async()=>{
  const responses=[plan,{shortlist:['full','auth','failed','partial','unknown','full'].map(candidateId=>({candidateId,relevance:90}))},assessments]
  const proxy=vi.fn(async(payload:any)=>({Result:{message:{role:'assistant',content:JSON.stringify(responses.shift())}}}))
  const request=vi.fn(async(path:string,body:any)=>{
   if(path.endsWith('/search'))return {searchId:'s1',candidates:candidates.filter(c=>c.candidateId!=='auth'),pending:[{suggestionId:'suggestion',name:'Key',endpoint:'https://key.example/mcp'}],registryStatus:'ok',limits:{maxCandidates:40,maxProbes:16,concurrency:2,maxResults:10,timeoutMs:6000}}
   if(path.endsWith('/probe'))return {results:verified.filter(v=>body.candidateIds.includes(v.candidateId)),progress:{checked:body.candidateIds.includes('failed')?4:2,hidden:body.candidateIds.includes('failed')?1:0}}
   throw new Error(path)
  })
  const progress=vi.fn()
  const result=await discoverMCPServices({proxy,request,confirm:async()=>[candidates[2]],description:'Search news and read articles',profile:{id:'profile',version:3},scope:'smart',language:'zh-CN',signal:new AbortController().signal,progress})
  expect(result.suggestions.map(item=>item.candidateId)).toEqual(['full','auth','partial'])
  expect(proxy.mock.calls.map(([payload])=>payload.tools[0].function.name)).toEqual(['plan_mcp_discovery','shortlist_mcp_candidates','assess_mcp_capabilities'])
  expect(new Set(proxy.mock.calls.map(([payload])=>payload.conversationId)).size).toBe(1)
  expect(request.mock.calls.slice(1).map(([,body])=>body.candidateIds)).toEqual([['full','auth'],['failed','partial']])
  expect(proxy.mock.calls[2][0].messages[1].content).not.toContain('"id":"failed"')
  expect(progress).toHaveBeenLastCalledWith({stage:'rank',total:4,checked:4,hidden:1})
 })
 it('keeps the original result and reuses the search session when web search fails',async()=>{
  const responses=[plan,{shortlist:[{candidateId:'full',relevance:90}]},assessments]
  const proxy=vi.fn(async()=>({Result:{message:{role:'assistant',content:JSON.stringify(responses.shift())}}}))
  const request=vi.fn(async(path:string,body:any)=>{
   if(body.webFor)throw new Error('network')
   if(path.endsWith('/search'))return {webEnabled:true,searchId:'s1',candidates,pending:[],registryStatus:'ok',limits:{maxCandidates:40,maxProbes:16,concurrency:2,maxResults:10,timeoutMs:6000}}
   return {results:[verified[0]],progress:{checked:1,hidden:0}}
  })
  const options={proxy,request,confirm:async()=>[],description:'Search news',profile:{id:'profile',version:1},scope:'smart' as const,language:'zh-CN',signal:new AbortController().signal,progress:()=>{}}
  const first=await discoverMCPServices(options)
  expect(request).toHaveBeenCalledTimes(2)
  expect(first.suggestions).toHaveLength(1)
  const second=await discoverMCPServices({...options,previous:first})
  expect(request.mock.calls[2][1]).toEqual({webFor:'s1'})
  expect(second.webStatus).toBe('failed')
  expect(second.suggestions).toEqual(first.suggestions)
  expect(proxy).toHaveBeenCalledTimes(3)
 })
 it('keeps a verified flight search tool omitted by the model, with other requirements still missing',()=>{
  const p=parseDiscoveryPlan({queries:['flight'],requiredCapabilities:['flight_search','baggage']})
  const result={...verified[0],tools:[{name:'google_flights_search',description:'Search itineraries'}]}
  const rows=rankDiscovery({assessments:[]},candidates,[result],p,'anonymous','s',6000,10)
  expect(rows).toHaveLength(1)
  expect(rows[0]).toMatchObject({matchedTools:['google_flights_search'],missing:['baggage']})
  expect(rankDiscovery({assessments:[]},candidates,[{...result,tools:[{name:'flight_status',description:'Track flights'}]}],p,'anonymous','s',6000,10)).toEqual([])
 })
 it('honors cancellation before contacting the Registry',async()=>{
  const controller=new AbortController()
  const request=vi.fn()
  const proxy=vi.fn(async()=>{controller.abort();return {}})
  await expect(discoverMCPServices({proxy,request,confirm:async()=>[],description:'Weather',profile:{id:'profile',version:1},scope:'smart',language:'en-US',signal:controller.signal,progress:()=>{}})).rejects.toMatchObject({name:'AbortError'})
  expect(request).not.toHaveBeenCalled()
 })
})
