import type {Params} from './api'
import {chooseSharedCopy} from './dialogs'
import {t} from './i18n'
type API=(path:string,params:Params)=>Promise<any>
export async function copyReceived(api:API,kind:'note'|'notebook',ownerId:string,sourceId:string,params:Params){
 const result=await api('/share/copyTargets',{ownerId,sourceId,kind})
 const targets=result.Targets||[]
 let policy:Params={}
 if(targets.length){
  const choice=await chooseSharedCopy(t('此共享内容已有副本。请选择复制新副本，或更新旧副本。'),targets)
  if(!choice)return null
  if(choice==='new')policy={copyMode:'new'}
  else {const target=targets.find((item:any)=>item.id===choice);if(!target)return null;policy={copyMode:'update',targetId:target.id,usn:target.usn}}
 }
 return api(kind==='note'?'/note/copySharedNote':'/notebook/copyShared',{...params,...policy})
}
