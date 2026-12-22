import { ref } from 'vue'
import * as KuaishouAuthService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/kuaishouauthservice.js'

export type KuaishouAccount = Awaited<ReturnType<typeof KuaishouAuthService.GetAccount>>
export type KuaishouLoginSession = Awaited<ReturnType<typeof KuaishouAuthService.StartLogin>>
export type KuaishouLoginStatus = Awaited<ReturnType<typeof KuaishouAuthService.PollLogin>>

export const kuaishouAccount = ref<KuaishouAccount>(null)
export const kuaishouLoginSession = ref<KuaishouLoginSession | null>(null)
export const kuaishouLoginStatus = ref<KuaishouLoginStatus | null>(null)
export const kuaishouAuthError = ref('')
export const kuaishouAuthBusy = ref(false)
let polling = false

export async function refreshKuaishouAccount() {
  try {
    kuaishouAccount.value = await KuaishouAuthService.GetAccount()
    kuaishouAuthError.value = ''
  } catch (error) {
    kuaishouAuthError.value = error instanceof Error ? error.message : String(error)
  }
}

export async function startKuaishouLogin() {
  kuaishouAuthBusy.value = true
  kuaishouAuthError.value = ''
  kuaishouLoginStatus.value = null
  try {
    kuaishouLoginSession.value = await KuaishouAuthService.StartLogin()
  } catch (error) {
    kuaishouAuthError.value = error instanceof Error ? error.message : String(error)
  } finally {
    kuaishouAuthBusy.value = false
  }
}

export async function pollKuaishouLogin() {
  if (!kuaishouLoginSession.value || polling) return
  polling = true
  try {
    const status = await KuaishouAuthService.PollLogin(kuaishouLoginSession.value.id)
    kuaishouLoginStatus.value = status
    if (status.status === 'success') {
      kuaishouAccount.value = status.account ?? null
      kuaishouLoginSession.value = null
    } else if (status.status === 'expired') {
      kuaishouLoginSession.value = null
    }
  } catch (error) {
    kuaishouAuthError.value = error instanceof Error ? error.message : String(error)
  } finally {
    polling = false
  }
}

export async function logoutKuaishou() {
  kuaishouAuthBusy.value = true
  try {
    await KuaishouAuthService.Logout()
    kuaishouAccount.value = null
    kuaishouLoginSession.value = null
    kuaishouLoginStatus.value = null
    kuaishouAuthError.value = ''
  } catch (error) {
    kuaishouAuthError.value = error instanceof Error ? error.message : String(error)
  } finally {
    kuaishouAuthBusy.value = false
  }
}
