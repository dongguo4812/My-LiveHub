import { ref } from 'vue'
import * as HuyaAuthService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/huyaauthservice.js'

export type HuyaAccount = Awaited<ReturnType<typeof HuyaAuthService.GetAccount>>
export type HuyaLoginSession = Awaited<ReturnType<typeof HuyaAuthService.StartLogin>>
export type HuyaLoginStatus = Awaited<ReturnType<typeof HuyaAuthService.PollLogin>>

export const huyaAccount = ref<HuyaAccount>(null)
export const huyaLoginSession = ref<HuyaLoginSession | null>(null)
export const huyaLoginStatus = ref<HuyaLoginStatus | null>(null)
export const huyaAuthError = ref('')
export const huyaAuthBusy = ref(false)
let polling = false

export async function refreshHuyaAccount() {
  try {
    huyaAccount.value = await HuyaAuthService.GetAccount()
    huyaAuthError.value = ''
  } catch (error) {
    huyaAuthError.value = error instanceof Error ? error.message : String(error)
  }
}

export async function startHuyaLogin() {
  huyaAuthBusy.value = true
  huyaAuthError.value = ''
  huyaLoginStatus.value = null
  try {
    huyaLoginSession.value = await HuyaAuthService.StartLogin()
  } catch (error) {
    huyaAuthError.value = error instanceof Error ? error.message : String(error)
  } finally {
    huyaAuthBusy.value = false
  }
}

export async function pollHuyaLogin() {
  if (!huyaLoginSession.value || polling) return
  polling = true
  try {
    const status = await HuyaAuthService.PollLogin(huyaLoginSession.value.id)
    huyaLoginStatus.value = status
    if (status.status === 'success') {
      huyaAccount.value = status.account ?? null
      huyaLoginSession.value = null
    } else if (status.status === 'expired') {
      huyaLoginSession.value = null
    }
  } catch (error) {
    huyaAuthError.value = error instanceof Error ? error.message : String(error)
  } finally {
    polling = false
  }
}

export async function logoutHuya() {
  huyaAuthBusy.value = true
  try {
    await HuyaAuthService.Logout()
    huyaAccount.value = null
    huyaLoginSession.value = null
    huyaLoginStatus.value = null
    huyaAuthError.value = ''
  } catch (error) {
    huyaAuthError.value = error instanceof Error ? error.message : String(error)
  } finally {
    huyaAuthBusy.value = false
  }
}
