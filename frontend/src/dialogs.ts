import { shallowRef } from 'vue'

type DialogRequest = {
  kind: 'alert' | 'confirm' | 'prompt' | 'checkbox' | 'shared-copy'
  message: string
  initialValue: string
  choices?: {id:string;title:string}[]
  resolve: (value: string | boolean | null) => void
}
export const activeDialog = shallowRef<DialogRequest | null>(null)
const queued: DialogRequest[] = []

function ask(kind: DialogRequest['kind'], message: string, initialValue = '', choices?: DialogRequest['choices']) {
  return new Promise<string | boolean | null>(resolve => {
    const request = { kind, message, initialValue, choices, resolve }
    if (activeDialog.value) queued.push(request)
    else activeDialog.value = request
  })
}
export async function confirmAction(message: string) { return await ask('confirm', message) === true }
export async function confirmNotebookDelete(message: string) { return await ask('checkbox', message) as string | null }
export async function promptText(message: string, initialValue = '') { return await ask('prompt', message, initialValue) as string | null }
export async function showNotice(message: string) { await ask('alert', message) }
export async function chooseSharedCopy(message:string,choices:{id:string;title:string}[]){return await ask('shared-copy',message,choices[0]?.id||'',choices) as string|null}
export function closeDialog(accepted: boolean, value = '') {
  const request = activeDialog.value
  if (!request) return
  activeDialog.value = queued.shift() || null
  request.resolve(request.kind === 'prompt'||request.kind === 'checkbox'||request.kind==='shared-copy' ? (accepted ? value : null) : accepted)
}
