import {afterEach,describe,expect,it,vi} from 'vitest'
import {managedNoteImage} from './noteMediaPolicy'
afterEach(()=>vi.unstubAllGlobals())
describe('managed media boundary',()=>{
 it('recognizes only owned-origin managed endpoints and legacy body references',()=>{
  vi.stubGlobal('location',{href:'https://notes.example/note'})
  const id='507f1f77bcf86cd799439011'
  for(const url of [`/api2/file/getImage?fileId=${id}`,`https://notes.example/api2/file/getImage?fileId=${id}`,`/api/file/getImage?fileId=${id}`,`/file/outputImage?fileId=${id}`,`leanote://file/getImage?fileId=${id}`,'/public/upload/image.png'])expect(managedNoteImage(url)).toBe(true)
  for(const url of [`https://evil.example/api2/file/getImage?fileId=${id}`,`//evil.example/api/file/getImage?fileId=${id}`,`https://notes.example:444/api2/file/getImage?fileId=${id}`,`/api2/admin/delete?fileId=${id}`,`/api2/file/getImage?fileId=${id}&fileId=other`,'/public/upload/../secret','data:image/svg+xml,<svg/>','javascript:alert(1)'])expect(managedNoteImage(url)).toBe(false)
 })
})
