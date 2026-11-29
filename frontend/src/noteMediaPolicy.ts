import DOMPurify from 'dompurify'
import {fileIdFromImageSrc} from './signedImages'

function managedImageSource(src:string):string {
 const current=fileIdFromImageSrc(src)
 if(current)return `/api2/file/getImage?fileId=${current}`
 const legacy=/^leanote:\/\/file\/getImage\?fileId=([a-f\d]{24})(?:&[^\s]*)?$/i.exec(src)
 if(legacy)return `/api2/file/getImage?fileId=${legacy[1].toLowerCase()}`
 try {
  const base=new URL(location.href),url=new URL(src,base)
  if(url.protocol!==base.protocol||url.hostname!==base.hostname||url.port!==base.port||url.username||url.password)return ''
  const ids=url.searchParams.getAll('fileId')
  if(['/api/file/getImage','/file/outputImage'].includes(url.pathname)&&ids.length===1&&/^[a-f\d]{24}$/i.test(ids[0]))return `/api2/file/getImage?fileId=${ids[0].toLowerCase()}`
  return url.pathname.startsWith('/public/upload/')?src:''
 }catch{return ''}
}
export function managedNoteImage(src:string):boolean { return !!managedImageSource(src) }

function externalImage(src:string):boolean {
 try {const base=new URL(location.href),url=new URL(src,base);return ['http:','https:'].includes(url.protocol)&&!url.username&&!url.password&&(url.protocol!==base.protocol||url.hostname!==base.hostname||url.port!==base.port)}catch{return false}
}

// This policy is applied to an inert fragment BEFORE adoption/signing. HTML
// sanitization alone does not prevent CSS/media/srcset from making requests.
export function protectNoteMedia(html:string,allowExternalImages=false):{html:string;blocked:number;origins:string[]} {
 const fragment=DOMPurify.sanitize(html,{RETURN_DOM_FRAGMENT:true,FORBID_TAGS:['svg','math','video','audio','source','track','iframe','object','embed','link','style','base','meta','form','input','button','select','textarea','template','noscript'],FORBID_ATTR:['style','srcset','background','poster','srcdoc','ping']})
 let blocked=0
 const origins=new Set<string>()
 for(const element of fragment.querySelectorAll('*')) {
  // Only img may load a resource. Links remain user-initiated navigation.
  for(const name of element.getAttributeNames())if((name==='src'&&element.tagName!=='IMG')||(name==='href'&&!['A','AREA'].includes(element.tagName))||name.endsWith(':href'))element.removeAttribute(name)
  if(element.tagName!=='IMG')continue
  const src=element.getAttribute('src')||''
  const managed=managedImageSource(src)
  const raster=/^data:image\/(?:png|jpeg|gif|webp|avif|bmp|x-icon);base64,[a-z\d+/=\s]+$/i.test(src)
  if(managed)element.setAttribute('src',managed)
  if(!managed&&!raster&&!(allowExternalImages&&externalImage(src))) {
   element.removeAttribute('src')
   element.setAttribute('data-blocked-media','true')
   if(externalImage(src)){blocked++;if(origins.size<8)origins.add(new URL(src,location.href).origin)}
  }
  element.setAttribute('referrerpolicy','no-referrer')
 }
 const holder=document.createElement('template');holder.content.append(fragment)
 return {html:holder.innerHTML,blocked,origins:[...origins]}
}
