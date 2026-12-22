import { ref } from 'vue'
import * as KuaishouSettingsService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/kuaishousettingsservice.js'

export type KuaishouSettings = Awaited<ReturnType<typeof KuaishouSettingsService.GetSettings>>

export const kuaishouSettings = ref<KuaishouSettings>({ room_id: '', auto_capture_enabled: false })
export const kuaishouSettingsBusy = ref(false)
export const kuaishouSettingsError = ref('')

export async function loadKuaishouSettings() {
  try {
    kuaishouSettings.value = await KuaishouSettingsService.GetSettings()
    kuaishouSettingsError.value = ''
  } catch (error) {
    kuaishouSettingsError.value = error instanceof Error ? error.message : String(error)
  }
}

export async function saveKuaishouRoomID(roomID: string) {
  kuaishouSettingsBusy.value = true
  kuaishouSettingsError.value = ''
  try {
    kuaishouSettings.value = await KuaishouSettingsService.UpdateRoomID(roomID)
    return true
  } catch (error) {
    kuaishouSettingsError.value = error instanceof Error ? error.message : String(error)
    return false
  } finally {
    kuaishouSettingsBusy.value = false
  }
}
