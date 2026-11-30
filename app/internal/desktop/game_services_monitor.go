package desktop

import (
	"github.com/dongguo4812/My-LiveHub/app/internal/games/lcu"
	"github.com/dongguo4812/My-LiveHub/app/internal/games/ocr"
	"github.com/dongguo4812/My-LiveHub/app/internal/games/shared"
)

// OCRWorkerSnapshot reports the actual shared OCR worker process.
type OCRWorkerSnapshot struct {
	Running bool `json:"running"`
	PID int `json:"pid"`
}

// GameServicesSnapshot combines the shared manager's lifecycle state with
// service-specific health information for the real-time monitor.
type GameServicesSnapshot struct {
	SharedServices []shared.ServiceSnapshot `json:"shared_services"`
	LCU lcu.Snapshot `json:"lcu"`
	OCR OCRWorkerSnapshot `json:"ocr"`
}

// GameServicesMonitorService is read-only and does not start, stop, or poll
// shared services. The page reads a point-in-time snapshot on its normal refresh.
type GameServicesMonitorService struct {
	manager *shared.Manager
	lcuService *lcu.Service
	ocrService *ocr.Service
}

func NewGameServicesMonitorService(manager *shared.Manager, lcuService *lcu.Service, ocrService *ocr.Service) *GameServicesMonitorService {
	return &GameServicesMonitorService{manager: manager, lcuService: lcuService, ocrService: ocrService}
}

func (s *GameServicesMonitorService) GetSnapshot() GameServicesSnapshot {
	if s == nil {
		return GameServicesSnapshot{SharedServices: []shared.ServiceSnapshot{}}
	}
	snapshot := GameServicesSnapshot{SharedServices: []shared.ServiceSnapshot{}}
	if s.manager != nil { snapshot.SharedServices = s.manager.Snapshot() }
	if s.lcuService != nil { snapshot.LCU = s.lcuService.Snapshot() }
	if s.ocrService != nil {
		snapshot.OCR.PID = s.ocrService.ProcessID()
		snapshot.OCR.Running = snapshot.OCR.PID > 0
	}
	return snapshot
}
