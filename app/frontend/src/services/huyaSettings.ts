import { ref } from 'vue'
import * as HuyaSettingsService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/huyasettingsservice.js'

export type HuyaSettings = Awaited<ReturnType<typeof HuyaSettingsService.GetSettings>>

export const huyaSettings = ref<HuyaSettings>({ room_id: '' })
export const huyaSettingsBusy = ref(false)
export const huyaSettingsError = ref('')

export async function loadHuyaSettings() {
  try {
    huyaSettings.value = await HuyaSettingsService.GetSettings()
    huyaSettingsError.value = ''
  } catch (error) {
    huyaSettingsError.value = error instanceof Error ? error.message : String(error)
  }
}

export async function saveHuyaRoomID(roomID: string) {
  huyaSettingsBusy.value = true
  huyaSettingsError.value = ''
  try {
    huyaSettings.value = await HuyaSettingsService.UpdateRoomID(roomID)
    return true
  } catch (error) {
    huyaSettingsError.value = error instanceof Error ? error.message : String(error)
    return false
  } finally {
    huyaSettingsBusy.value = false
  }
}
