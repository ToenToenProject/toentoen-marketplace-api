package admin

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"toentoen-backend/internal/domain/merchant/business"
	"toentoen-backend/internal/domain/notification"
	"toentoen-backend/internal/domain/realtime"
	"toentoen-backend/internal/domain/shared/models"
	"toentoen-backend/pkg/database"
	"toentoen-backend/pkg/utils"
)

type BusinessAdminService interface {
	InviteAdmin(requesterID, businessID string, input models.InviteAdminInput) error
	RespondOwnerApproval(ownerID, businessID, assignmentID string, input models.RespondOwnerApprovalInput) error
	RespondToInvitation(adminID, assignmentID string, input models.RespondInvitationInput) error

	UpdateAdminAssignment(requesterID, businessID, assignmentID string, input models.UpdateAssignmentInput) error

	// Grace Period 3 Hari (Pemecatan & Resign)
	TerminateAdmin(requesterID, businessID, assignmentID string) error
	ResignFromBusiness(adminID, assignmentID string) error
	CancelTermination(requesterID, assignmentID string) error

	GetAdminsByOwner(ownerID string) ([]models.AdminTreeResponse, error)
	GetMyAssignments(adminID string) ([]models.AdminAssignmentListItem, error)
	GetAdminTree(requesterID, businessID string) (*models.AdminTreeResponse, error)

	// Permission Management & Notifications
	GetPermissions(requesterID, businessID, targetAssignmentID string) (*models.PermissionResponse, error)
	UpdatePermissions(requesterID, businessID, targetAssignmentID string, input models.UpdatePermissionsInput) (*models.PermissionResponse, error)
	ToggleNotification(requesterID, businessID, targetAssignmentID string, isEnabled bool) (*models.ToggleAdminNotificationResponse, error)
	SetHub(hub *realtime.Hub)
}

type businessAdminService struct {
	adminRepo    BusinessAdminRepository
	bizRepo      business.BusinessRepository
	notifService notification.NotificationService
	hub          *realtime.Hub
}

func NewBusinessAdminService(adminRepo BusinessAdminRepository, bizRepo business.BusinessRepository, notifService notification.NotificationService) BusinessAdminService {
	return &businessAdminService{
		adminRepo:    adminRepo,
		bizRepo:      bizRepo,
		notifService: notifService,
	}
}

func (s *businessAdminService) SetHub(hub *realtime.Hub) {
	s.hub = hub
}

func (s *businessAdminService) emitAssignmentUpdated(assignmentID, businessID, adminID, status string, recipients []string) {
	if s.hub == nil || len(recipients) == 0 {
		return
	}
	s.hub.BroadcastToUsers(recipients, realtime.WSEvent{
		Type: "admin_assignment_updated",
		Data: map[string]interface{}{
			"assignment_id": assignmentID,
			"business_id":   businessID,
			"admin_id":      adminID,
			"status":        status,
			"updated_at":    time.Now(),
		},
	})
}

func (s *businessAdminService) InviteAdmin(requesterID, businessID string, input models.InviteAdminInput) error {
	biz, err := s.bizRepo.FindBusinessByID(businessID)
	if err != nil {
		return errors.New("toko tidak ditemukan")
	}

	isOwner := biz.AccountID == requesterID
	isSupervisor := false

	if !isOwner {
		requesterAssignment, errA := s.adminRepo.GetActiveAssignment(requesterID, businessID)
		if errA == nil && requesterAssignment != nil && requesterAssignment.Role == "supervisor" {
			isSupervisor = true
		}
	}

	if !isOwner && !isSupervisor {
		return errors.New("forbidden: Anda tidak memiliki izin untuk merekrut admin di toko ini")
	}

	// Supervisors may only invite candidates into the 'staff' role.
	if isSupervisor {
		if input.Role != "staff" {
			return errors.New("supervisor hanya dapat mengundang staf/admin biasa")
		}
	}



	// Lookup candidate admin account.
	targetAccount, err := s.adminRepo.FindAccountByInvitationCode(input.InvitationCode)
	if err != nil {
		return errors.New("akun dengan Invitation Code tersebut tidak ditemukan")
	}

	if targetAccount.Role != "business_admin" {
		return errors.New("akun tersebut bukan terdaftar sebagai business admin")
	}

	if targetAccount.AccountID == requesterID {
		return errors.New("Anda tidak dapat mengundang diri Anda sendiri")
	}

	// Check whether target already has an assignment for this store.
	existing, _ := s.adminRepo.GetAssignmentByAdminAndBusiness(targetAccount.AccountID, businessID)
	if existing != nil {
		switch existing.Status {
		case "active":
			return errors.New("admin ini sudah aktif bekerja di toko Anda")
		case "pending":
			return errors.New("undangan untuk admin ini sedang menunggu respons")
		case "pending_owner_approval":
			return errors.New("pengajuan undangan untuk admin ini sedang menunggu persetujuan Owner")
		case "scheduled_for_deletion":
			return errors.New("admin ini sedang dalam masa transisi penghentian akses di toko ini")
		case "rejected":
			if existing.RejectionCount >= 3 && existing.LastRejectedAt != nil {
				if time.Since(*existing.LastRejectedAt) < 7*24*time.Hour {
					cooldownEnd := existing.LastRejectedAt.Add(7 * 24 * time.Hour).Format("02 Jan 2006 15:04")
					return fmt.Errorf("admin ini telah menolak undangan 3 kali berturut-turut. Anda baru dapat mengundang kembali setelah %s", cooldownEnd)
				}
				// Reset rejection cooldown if 7 days have elapsed.
				existing.RejectionCount = 0
			}
		}
	}

	if err := s.adminRepo.CreateAdminProfileIfNotExist(targetAccount.AccountID); err != nil {
		return errors.New("gagal memproses profil admin")
	}

	assignmentID := utils.GenerateUUID("ASN")
	businessName := "Toko Anda"
	if biz.BusinessName != nil {
		businessName = *biz.BusinessName
	}

	if isOwner {
		// Owner workflow: directly issue invitation to candidate admin.
		if existing != nil {
			existing.Role = input.Role
			existing.SupervisorID = nil // Owner langsung yang merekrut
			existing.InvitedBy = requesterID
			existing.Status = "pending"
			if err := s.adminRepo.UpdateAssignment(existing); err != nil {
				return errors.New("gagal mengirimkan undangan")
			}
			assignmentID = existing.AssignmentID
		} else {
			newAssignment := models.BusinessAdminAssignment{
				AssignmentID: assignmentID,
				AdminID:      targetAccount.AccountID,
				BusinessID:   businessID,
				InvitedBy:    requesterID,
				SupervisorID: nil, // Owner langsung yang merekrut
				Role:         input.Role,
				Status:       "pending",
			}
			if err := s.adminRepo.CreateAssignment(&newAssignment); err != nil {
				return errors.New("gagal mengirimkan undangan")
			}
		}

		// Dispatch notification and push alert to candidate admin.
		go s.notifService.SendNotification(
			[]string{targetAccount.AccountID},
			requesterID,
			"admin_invitation",
			assignmentID,
			"Undangan Admin Toko",
			fmt.Sprintf("Toko %s mengundang Anda untuk bergabung sebagai %s.", businessName, input.Role),
			map[string]interface{}{
				"assignment_id": assignmentID,
				"business_id":   businessID,
				"business_name": businessName,
				"role":          input.Role,
			},
			nil,
		)

	} else if isSupervisor {
		// ALUR SUPERVISOR: Ajukan persetujuan ke Owner terlebih dahulu
		if existing != nil {
			existing.Role = "staff"
			existing.SupervisorID = &requesterID
			existing.InvitedBy = requesterID
			existing.Status = "pending_owner_approval"
			if err := s.adminRepo.UpdateAssignment(existing); err != nil {
				return errors.New("gagal mengajukan undangan")
			}
			assignmentID = existing.AssignmentID
		} else {
			newAssignment := models.BusinessAdminAssignment{
				AssignmentID: assignmentID,
				AdminID:      targetAccount.AccountID,
				BusinessID:   businessID,
				InvitedBy:    requesterID,
				SupervisorID: &requesterID,
				Role:         "staff",
				Status:       "pending_owner_approval",
			}
			if err := s.adminRepo.CreateAssignment(&newAssignment); err != nil {
				return errors.New("gagal mengajukan undangan")
			}
		}

		// Dispatch notification and push alert to owner for approval.
		go s.notifService.SendNotification(
			[]string{biz.AccountID},
			requesterID,
			"spv_admin_invitation_approval",
			assignmentID,
			"Persetujuan Penambahan Admin",
			fmt.Sprintf("Supervisor mengajukan penambahan %s sebagai staff di toko %s.", targetAccount.FirstName, businessName),
			map[string]interface{}{
				"assignment_id": assignmentID,
				"business_id":   businessID,
				"business_name": businessName,
				"admin_name":    targetAccount.FirstName,
				"role":          "staff",
			},
			nil,
		)
	}

	inviteStatus := "pending"
	if !isOwner {
		inviteStatus = "pending_owner_approval"
	}
	go s.emitAssignmentUpdated(assignmentID, businessID, targetAccount.AccountID, inviteStatus, []string{targetAccount.AccountID, biz.AccountID, requesterID})

	return nil
}

func (s *businessAdminService) RespondOwnerApproval(ownerID, businessID, assignmentID string, input models.RespondOwnerApprovalInput) error {
	biz, err := s.bizRepo.FindBusinessByIDAndOwner(businessID, ownerID)
	if err != nil {
		return errors.New("forbidden: Anda bukan pemilik toko ini")
	}

	assignment, err := s.adminRepo.GetAssignmentByID(assignmentID)
	if err != nil {
		return errors.New("data penugasan tidak ditemukan")
	}

	if assignment.BusinessID != businessID || assignment.Status != "pending_owner_approval" {
		return errors.New("penugasan ini tidak dalam status menunggu persetujuan Owner")
	}

	businessName := "Toko Anda"
	if biz.BusinessName != nil {
		businessName = *biz.BusinessName
	}

	adminName := "Admin"
	if assignment.Admin != nil && assignment.Admin.Account.FirstName != "" {
		adminName = assignment.Admin.Account.FirstName
	}

	if input.Action == "approve" {
		assignment.Status = "pending"
		if err := s.adminRepo.UpdateAssignment(assignment); err != nil {
			return errors.New("gagal menyetujui pengajuan")
		}

		// Notifikasi ke Supervisor: Pengajuan disetujui
		go s.notifService.SendNotification(
			[]string{assignment.InvitedBy},
			ownerID,
			"spv_approval_result",
			assignmentID,
			"Pengajuan Admin Disetujui",
			fmt.Sprintf("Owner menyetujui penambahan %s di toko %s. Undangan telah diteruskan.", adminName, businessName),
			map[string]interface{}{
				"assignment_id": assignmentID,
				"business_id":   businessID,
				"status":        "approved",
			},
			nil,
		)

		// Dispatch official store invitation notification to candidate admin.
		go s.notifService.SendNotification(
			[]string{assignment.AdminID},
			ownerID,
			"admin_invitation",
			assignmentID,
			"Undangan Admin Toko",
			fmt.Sprintf("Toko %s mengundang Anda untuk bergabung sebagai %s.", businessName, assignment.Role),
			map[string]interface{}{
				"assignment_id": assignmentID,
				"business_id":   businessID,
				"business_name": businessName,
				"role":          assignment.Role,
			},
			nil,
		)

	} else if input.Action == "reject" {
		assignment.Status = "rejected"
		if err := s.adminRepo.UpdateAssignment(assignment); err != nil {
			return errors.New("gagal menolak pengajuan")
		}

		// Notify supervisor of owner rejection.
		go s.notifService.SendNotification(
			[]string{assignment.InvitedBy},
			ownerID,
			"spv_approval_result",
			assignmentID,
			"Pengajuan Admin Ditolak",
			fmt.Sprintf("Owner menolak pengajuan penambahan %s di toko %s.", adminName, businessName),
			map[string]interface{}{
				"assignment_id": assignmentID,
				"business_id":   businessID,
				"status":        "rejected",
			},
			nil,
		)
	}

	go s.emitAssignmentUpdated(assignmentID, businessID, assignment.AdminID, assignment.Status, []string{assignment.AdminID, assignment.InvitedBy, ownerID})

	return nil
}

func (s *businessAdminService) RespondToInvitation(adminID, assignmentID string, input models.RespondInvitationInput) error {
	assignment, err := s.adminRepo.GetAssignmentByID(assignmentID)
	if err != nil {
		return errors.New("undangan tidak ditemukan")
	}

	if assignment.AdminID != adminID {
		return errors.New("forbidden: undangan ini bukan milik Anda")
	}

	if assignment.Status == "pending_owner_approval" {
		return errors.New("undangan ini masih menunggu persetujuan Owner toko")
	}

	if assignment.Status != "pending" {
		return errors.New("undangan ini sudah diproses atau tidak lagi valid")
	}

	biz, _ := s.bizRepo.FindBusinessByID(assignment.BusinessID)
	businessName := "Toko"
	if biz != nil && biz.BusinessName != nil {
		businessName = *biz.BusinessName
	}

	adminName := "Admin"
	if assignment.Admin != nil && assignment.Admin.Account.FirstName != "" {
		adminName = assignment.Admin.Account.FirstName
	}

	recipients := []string{}
	if biz != nil {
		recipients = append(recipients, biz.AccountID) // Owner
	}
	if assignment.SupervisorID != nil && *assignment.SupervisorID != "" && *assignment.SupervisorID != biz.AccountID {
		recipients = append(recipients, *assignment.SupervisorID) // Supervisor
	}

	if input.Action == "accept" {
		assignment.Status = "active"
		assignment.RejectionCount = 0
		assignment.LastRejectedAt = nil
		if err := s.adminRepo.UpdateAssignment(assignment); err != nil {
			return errors.New("gagal menerima undangan")
		}

		// Notifikasi ke Owner & SPV: Admin bergabung
		go s.notifService.SendNotification(
			recipients,
			adminID,
			"admin_joined",
			assignmentID,
			"Admin Baru Bergabung",
			fmt.Sprintf("%s telah menerima undangan dan resmi bergabung di toko %s sebagai %s.", adminName, businessName, assignment.Role),
			map[string]interface{}{
				"assignment_id": assignmentID,
				"business_id":   assignment.BusinessID,
				"admin_id":      adminID,
				"role":          assignment.Role,
			},
			nil,
		)

	} else if input.Action == "reject" {
		assignment.Status = "rejected"
		assignment.RejectionCount++
		now := time.Now()
		assignment.LastRejectedAt = &now

		if err := s.adminRepo.UpdateAssignment(assignment); err != nil {
			return errors.New("gagal menolak undangan")
		}

		// Notifikasi ke Owner & SPV: Admin menolak undangan
		go s.notifService.SendNotification(
			recipients,
			adminID,
			"admin_rejected_invitation",
			assignmentID,
			"Undangan Ditolak",
			fmt.Sprintf("%s menolak undangan untuk bergabung di toko %s.", adminName, businessName),
			map[string]interface{}{
				"assignment_id": assignmentID,
				"business_id":   assignment.BusinessID,
				"admin_id":      adminID,
			},
			nil,
		)
	}

	wsRecipients := append([]string{adminID}, recipients...)
	go s.emitAssignmentUpdated(assignmentID, assignment.BusinessID, adminID, assignment.Status, wsRecipients)

	return nil
}

func (s *businessAdminService) UpdateAdminAssignment(requesterID, businessID, assignmentID string, input models.UpdateAssignmentInput) error {
	biz, err := s.bizRepo.FindBusinessByID(businessID)
	if err != nil {
		return errors.New("toko tidak ditemukan")
	}

	isOwner := biz.AccountID == requesterID
	isSupervisor := false

	if !isOwner {
		requesterAssignment, errA := s.adminRepo.GetActiveAssignment(requesterID, businessID)
		if errA == nil && requesterAssignment != nil && requesterAssignment.Role == "supervisor" {
			isSupervisor = true
		}
	}

	if !isOwner && !isSupervisor {
		return errors.New("forbidden: hanya Owner atau Supervisor aktif yang dapat memperbarui penugasan admin")
	}

	assignment, err := s.adminRepo.GetAssignmentByID(assignmentID)
	if err != nil {
		// Fallback: look up by admin_id and business_id.
		assignment, err = s.adminRepo.GetAssignmentByAdminAndBusiness(assignmentID, businessID)
		if err != nil {
			return errors.New("penugasan admin tidak ditemukan")
		}
	}

	if assignment.BusinessID != businessID {
		return errors.New("admin ini tidak bekerja di toko yang ditentukan")
	}

	// Aturan wewenang Supervisor:
	if isSupervisor {
		// Supervisors cannot modify peer supervisors.
		if assignment.Role == "supervisor" {
			return errors.New("forbidden: Supervisor tidak dapat mengubah sesama Supervisor")
		}
		// Supervisors may only manage direct subordinate staff.
		if assignment.SupervisorID == nil || *assignment.SupervisorID != requesterID {
			return errors.New("forbidden: Anda hanya dapat memperbarui staf yang langsung berada di bawah Anda")
		}
		// Only owners may promote staff to supervisor.
		if input.Role != nil && *input.Role == "supervisor" {
			return errors.New("forbidden: hanya pemilik toko (owner) yang dapat mengangkat staf menjadi supervisor")
		}
	}

	// 🚨 ATURAN DEMOSI SUPERVISOR -> STAFF: Seluruh bawahan otomatis dialihkan ke Owner
	if assignment.Role == "supervisor" && input.Role != nil && *input.Role == "staff" {
		_ = s.adminRepo.ReassignSubordinatesToOwner(businessID, assignment.AdminID)
	}

	if input.Role != nil {
		assignment.Role = *input.Role
	}
	if input.SupervisorID != nil {
		if *input.SupervisorID == "" {
			assignment.SupervisorID = nil
		} else {
			assignment.SupervisorID = input.SupervisorID
		}
	}
	if err := s.adminRepo.UpdateAssignment(assignment); err != nil {
		return errors.New("gagal memperbarui penugasan admin")
	}

	businessName := "Toko"
	if biz.BusinessName != nil {
		businessName = *biz.BusinessName
	}

	// Broadcast administrative activity notice to store team members excluding actor.
	recipients := s.getBusinessTeamRecipients(businessID, requesterID)
	if len(recipients) > 0 {
		targetAdminName := "Staf"
		if assignment.Admin != nil && assignment.Admin.Account.FirstName != "" {
			targetAdminName = strings.TrimSpace(assignment.Admin.Account.FirstName + " " + assignment.Admin.Account.LastName)
		}
		go s.notifService.SendNotification(
			recipients,
			requesterID,
			"admin_role_changed",
			assignment.AssignmentID,
			"Pembaruan Peran Tim Toko",
			fmt.Sprintf("Peran %s di toko %s telah diperbarui menjadi %s.", targetAdminName, businessName, assignment.Role),
			map[string]interface{}{
				"assignment_id": assignment.AssignmentID,
				"business_id":   businessID,
				"target_admin":  targetAdminName,
				"new_role":      assignment.Role,
			},
			nil,
		)
	}

	return nil
}

func (s *businessAdminService) TerminateAdmin(requesterID, businessID, assignmentID string) error {
	biz, err := s.bizRepo.FindBusinessByID(businessID)
	if err != nil {
		return errors.New("toko tidak ditemukan")
	}

	isOwner := biz.AccountID == requesterID
	isSupervisor := false

	if !isOwner {
		requesterAssignment, errA := s.adminRepo.GetActiveAssignment(requesterID, businessID)
		if errA == nil && requesterAssignment != nil && requesterAssignment.Role == "supervisor" {
			isSupervisor = true
		}
	}

	if !isOwner && !isSupervisor {
		return errors.New("forbidden: Anda tidak memiliki izin untuk memberhentikan admin di toko ini")
	}

	assignment, err := s.adminRepo.GetAssignmentByID(assignmentID)
	if err != nil {
		return errors.New("penugasan admin tidak ditemukan")
	}

	if assignment.BusinessID != businessID || assignment.Status != "active" {
		return errors.New("admin ini tidak dalam status aktif di toko ini")
	}

	// Supervisors may only terminate direct subordinates.
	if isSupervisor {
		if assignment.SupervisorID == nil || *assignment.SupervisorID != requesterID {
			return errors.New("forbidden: supervisor hanya dapat memberhentikan staf di bawahnya")
		}
	}

	// If terminated admin is a supervisor, reassign subordinates to owner.
	if assignment.Role == "supervisor" {
		_ = s.adminRepo.ReassignSubordinatesToOwner(businessID, assignment.AdminID)
	}

	scheduledAt := time.Now().Add(72 * time.Hour)
	initiatedBy := "owner"
	if isSupervisor {
		initiatedBy = "supervisor"
	}

	assignment.Status = "scheduled_for_deletion"
	assignment.DeletionScheduledAt = &scheduledAt
	assignment.DeletionInitiatedBy = &initiatedBy

	if err := s.adminRepo.UpdateAssignment(assignment); err != nil {
		return errors.New("gagal menjadwalkan pemberhentian admin")
	}

	businessName := "Toko"
	if biz.BusinessName != nil {
		businessName = *biz.BusinessName
	}

	// Notifikasi ke Admin: Notice 3 Hari
	go s.notifService.SendNotification(
		[]string{assignment.AdminID},
		requesterID,
		"admin_termination_scheduled",
		assignmentID,
		"Pemberitahuan Penghentian Akses",
		fmt.Sprintf("Akses Anda di toko %s akan dinonaktifkan dalam 3 hari (efektif %s). Selama masa ini akses Anda adalah Read-Only.", businessName, scheduledAt.Format("02 Jan 2006 15:04")),
		map[string]interface{}{
			"assignment_id": assignmentID,
			"business_id":   businessID,
			"effective_at":  scheduledAt.Format(time.RFC3339),
		},
		nil,
	)

	go s.emitAssignmentUpdated(assignmentID, businessID, assignment.AdminID, "scheduled_for_deletion", []string{assignment.AdminID, biz.AccountID, requesterID})

	return nil
}

func (s *businessAdminService) ResignFromBusiness(adminID, assignmentID string) error {
	assignment, err := s.adminRepo.GetAssignmentByID(assignmentID)
	if err != nil {
		return errors.New("penugasan tidak ditemukan")
	}

	if assignment.AdminID != adminID {
		return errors.New("forbidden: penugasan ini bukan milik Anda")
	}

	if assignment.Status != "active" {
		return errors.New("Anda tidak dalam status aktif di toko ini")
	}

	biz, _ := s.bizRepo.FindBusinessByID(assignment.BusinessID)
	businessName := "Toko"
	if biz != nil && biz.BusinessName != nil {
		businessName = *biz.BusinessName
	}

	// If a supervisor resigns, reassign subordinates to owner.
	if assignment.Role == "supervisor" {
		_ = s.adminRepo.ReassignSubordinatesToOwner(assignment.BusinessID, adminID)
	}

	scheduledAt := time.Now().Add(72 * time.Hour)
	initiatedBy := "self"

	assignment.Status = "scheduled_for_deletion"
	assignment.DeletionScheduledAt = &scheduledAt
	assignment.DeletionInitiatedBy = &initiatedBy

	if err := s.adminRepo.UpdateAssignment(assignment); err != nil {
		return errors.New("gagal memproses pengunduran diri")
	}

	adminName := "Admin"
	if assignment.Admin != nil && assignment.Admin.Account.FirstName != "" {
		adminName = assignment.Admin.Account.FirstName
	}

	recipients := []string{}
	if biz != nil {
		recipients = append(recipients, biz.AccountID)
	}
	if assignment.SupervisorID != nil && *assignment.SupervisorID != "" && *assignment.SupervisorID != biz.AccountID {
		recipients = append(recipients, *assignment.SupervisorID)
	}

	// Notifikasi ke Owner & SPV: Admin Resign
	go s.notifService.SendNotification(
		recipients,
		adminID,
		"admin_resignation_notice",
		assignmentID,
		"Pengunduran Diri Admin",
		fmt.Sprintf("%s mengajukan pengunduran diri dari toko %s dengan masa notice 3 hari (efektif %s).", adminName, businessName, scheduledAt.Format("02 Jan 2006 15:04")),
		map[string]interface{}{
			"assignment_id": assignmentID,
			"business_id":   assignment.BusinessID,
			"admin_name":    adminName,
			"effective_at":  scheduledAt.Format(time.RFC3339),
		},
		nil,
	)

	go s.emitAssignmentUpdated(assignmentID, assignment.BusinessID, adminID, "scheduled_for_deletion", append([]string{adminID}, recipients...))

	return nil
}

func (s *businessAdminService) CancelTermination(requesterID, assignmentID string) error {
	assignment, err := s.adminRepo.GetAssignmentByID(assignmentID)
	if err != nil {
		return errors.New("penugasan tidak ditemukan")
	}

	if assignment.Status != "scheduled_for_deletion" {
		return errors.New("penugasan ini tidak dalam masa transisi penghentian")
	}

	biz, _ := s.bizRepo.FindBusinessByID(assignment.BusinessID)
	isOwner := biz != nil && biz.AccountID == requesterID
	isAdminSelf := assignment.AdminID == requesterID

	if assignment.DeletionInitiatedBy != nil && *assignment.DeletionInitiatedBy == "self" {
		// Voluntary resignation can only be cancelled by the admin or owner.
		if !isAdminSelf && !isOwner {
			return errors.New("forbidden: Anda tidak berhak membatalkan pengunduran diri ini")
		}
	} else {
		// Involuntary termination can only be cancelled by owner or hiring supervisor.
		if !isOwner && (assignment.SupervisorID == nil || *assignment.SupervisorID != requesterID) {
			return errors.New("forbidden: Anda tidak berhak membatalkan pemberhentian ini")
		}
	}

	assignment.Status = "active"
	assignment.DeletionScheduledAt = nil
	assignment.DeletionInitiatedBy = nil

	if err := s.adminRepo.UpdateAssignment(assignment); err != nil {
		return errors.New("gagal membatalkan penghentian akses")
	}

	businessName := "Toko"
	if biz != nil && biz.BusinessName != nil {
		businessName = *biz.BusinessName
	}

	// Notifikasi pemulihan status
	allRecipients := []string{assignment.AdminID}
	if biz != nil {
		allRecipients = append(allRecipients, biz.AccountID)
	}

	go s.notifService.SendNotification(
		allRecipients,
		requesterID,
		"admin_termination_cancelled",
		assignmentID,
		"Akses Toko Dipulihkan",
		fmt.Sprintf("Penghentian akses untuk toko %s telah dibatalkan. Status admin kembali aktif normal.", businessName),
		map[string]interface{}{
			"assignment_id": assignmentID,
			"business_id":   assignment.BusinessID,
		},
		nil,
	)

	go s.emitAssignmentUpdated(assignmentID, assignment.BusinessID, assignment.AdminID, "active", allRecipients)

	return nil
}

func (s *businessAdminService) GetAdminTree(requesterID, businessID string) (*models.AdminTreeResponse, error) {
	biz, err := s.bizRepo.FindBusinessByID(businessID)
	if err != nil {
		return nil, errors.New("toko tidak ditemukan")
	}

	isOwner := biz.AccountID == requesterID
	if !isOwner {
		activeAssignment, errA := s.adminRepo.GetActiveAssignment(requesterID, businessID)
		if errA != nil || activeAssignment == nil {
			return nil, errors.New("forbidden: Anda tidak memiliki akses ke toko ini")
		}
	}

	ownerAccount, err := s.adminRepo.FindAccountByID(biz.AccountID)
	if err != nil {
		return nil, errors.New("data pemilik toko tidak ditemukan")
	}

	allAssignments, err := s.adminRepo.GetAssignmentsByBusinessID(businessID)
	if err != nil {
		return nil, errors.New("gagal mengambil data admin toko")
	}

	businessName := "Toko"
	if biz.BusinessName != nil {
		businessName = *biz.BusinessName
	}

	response := &models.AdminTreeResponse{
		BusinessID:   businessID,
		BusinessName: businessName,
		Owner: models.AdminTreeNode{
			AccountID: ownerAccount.AccountID,
			Name:      ownerAccount.FirstName + " " + ownerAccount.LastName,
			Username:  ownerAccount.Username,
			AvatarURL: ownerAccount.ProfilePictureUrl,
			Role:      "owner",
		},
		Supervisors: []models.AdminTreeNode{},
		DirectStaff: []models.AdminTreeNode{},
	}

	// Map supervisor nodes
	spvMap := make(map[string]*models.AdminTreeNode)
	var staffAssignments []models.BusinessAdminAssignment

	for _, a := range allAssignments {
		if a.Status != "active" && a.Status != "scheduled_for_deletion" {
			continue
		}

		node := models.AdminTreeNode{
			AccountID:    a.AdminID,
			AssignmentID: a.AssignmentID,
			Name:         a.Admin.Account.FirstName + " " + a.Admin.Account.LastName,
			Username:     a.Admin.Account.Username,
			AvatarURL:    a.Admin.Account.ProfilePictureUrl,
			Role:                 a.Role,
			Status:               a.Status,
			IsNotifyOwnerEnabled: a.IsNotifyOwnerEnabled,
			Subordinates:         []models.AdminTreeNode{},
			// Load custom permissions from database if present.
			// Defaults: supervisor receives all true; staff receives all false.
			Permissions: func() models.AdminPermissions {
				if a.Permissions != nil && len(a.Permissions) > 0 {
					normalized := make(models.AdminPermissions, len(models.AllPermissions))
					for _, k := range models.AllPermissions {
						normalized[k] = a.Permissions[k]
					}
					return normalized
				}
				if a.Role == "supervisor" {
					return models.AdminPermissions{}.AllTrue()
				}
				return models.AdminPermissions{}
			}(),
		}

		if a.Role == "supervisor" {
			spvNode := node
			spvMap[a.AdminID] = &spvNode
		} else {
			staffAssignments = append(staffAssignments, a)
		}
	}

	// Organize staff under respective supervisors or direct store staff.
	for _, a := range staffAssignments {
		perms := a.Permissions
		if perms == nil {
			perms = models.AdminPermissions{}
		}
		node := models.AdminTreeNode{
			AccountID:    a.AdminID,
			AssignmentID: a.AssignmentID,
			Name:         a.Admin.Account.FirstName + " " + a.Admin.Account.LastName,
			Username:     a.Admin.Account.Username,
			AvatarURL:    a.Admin.Account.ProfilePictureUrl,
			Role:                 a.Role,
			Status:               a.Status,
			IsNotifyOwnerEnabled: a.IsNotifyOwnerEnabled,
			Permissions:          perms,
		}

		if a.SupervisorID != nil && spvMap[*a.SupervisorID] != nil {
			spvMap[*a.SupervisorID].Subordinates = append(spvMap[*a.SupervisorID].Subordinates, node)
		} else {
			response.DirectStaff = append(response.DirectStaff, node)
		}
	}

	for _, spv := range spvMap {
		response.Supervisors = append(response.Supervisors, *spv)
	}

	return response, nil
}

func (s *businessAdminService) GetAdminsByOwner(ownerID string) ([]models.AdminTreeResponse, error) {
	businesses, err := s.bizRepo.GetBusinessListWithPreviews(ownerID, "owner", "", 0, nil, "", 1000) // Ambil cukup banyak
	if err != nil {
		return nil, errors.New("gagal mengambil daftar toko")
	}

	var allTrees []models.AdminTreeResponse
	for _, biz := range businesses {
		tree, err := s.GetAdminTree(ownerID, biz.BusinessID)
		if err == nil && tree != nil {
			allTrees = append(allTrees, *tree)
		}
	}

	return allTrees, nil
}

// List businesses where admin is assigned.
func (s *businessAdminService) GetMyAssignments(adminID string) ([]models.AdminAssignmentListItem, error) {
	assignments, err := s.adminRepo.GetAssignmentsByAdminID(adminID)
	if err != nil {
		return nil, err
	}

	var response []models.AdminAssignmentListItem
	for _, assignment := range assignments {
		var mainImage string
		if assignment.Business != nil {
			if assignment.Business.LogoURL != nil && *assignment.Business.LogoURL != "" {
				mainImage = *assignment.Business.LogoURL
			} else if len(assignment.Business.BusinessImages) > 0 {
				mainImage = assignment.Business.BusinessImages[0]
			}

			var fullAddress string
			if assignment.Business.AddressDetail != nil {
				fullAddress += *assignment.Business.AddressDetail
			}
			if assignment.Business.City != nil {
				if fullAddress != "" {
					fullAddress += ", "
				}
				fullAddress += *assignment.Business.City
			}
			if assignment.Business.Province != nil {
				if fullAddress != "" {
					fullAddress += ", "
				}
				fullAddress += *assignment.Business.Province
			}

			bizName := ""
			if assignment.Business.BusinessName != nil {
				bizName = *assignment.Business.BusinessName
			}

			ownerName := "" // Biarkan kosong atau jika diperlukan bisa diambil dari repo

			// Evaluate permissions: custom JSONB overrides default role baselines.
			perms := assignment.Permissions
			if perms != nil && len(perms) > 0 {
				normalized := make(models.AdminPermissions, len(models.AllPermissions))
				for _, k := range models.AllPermissions {
					normalized[k] = perms[k]
				}
				perms = normalized
			} else if assignment.Role == "supervisor" {
				perms = models.AdminPermissions{}.AllTrue()
			} else {
				perms = models.AdminPermissions{}
			}

			var isOpenNow bool
			var isManuallyClosed bool = true
			if assignment.Business != nil {
				isManuallyClosed = assignment.Business.IsManuallyClosed
				isOpenNow = utils.CalculateStoreStatus(assignment.Business.IsManuallyClosed, assignment.Business.Hours, assignment.Business.ConfirmedOpenDate, assignment.Business.ConfirmedOvertimeDate)
			}

			item := models.AdminAssignmentListItem{
				AssignmentID: assignment.AssignmentID,
				Role:         assignment.Role,
				Status:       assignment.Status,
				Permissions:  perms,
				Business: models.BusinessListItem{
					BusinessID:          assignment.BusinessID,
					BusinessName:        bizName,
					OwnerName:           ownerName,
					LogoURL:             mainImage,
					Address:             fullAddress,
					AverageRating:       0,
					TotalProductReviews: 0,
					IsOpenNow:           isOpenNow,
					IsManuallyClosed:    isManuallyClosed,
				},
			}
			response = append(response, item)
		}
	}

	return response, nil
}

func (s *businessAdminService) GetPermissions(requesterID, businessID, targetAssignmentID string) (*models.PermissionResponse, error) {
	target, err := s.adminRepo.GetPermissions(businessID, targetAssignmentID)
	if err != nil {
		return nil, errors.New("admin atau penugasan tidak ditemukan di toko ini")
	}

	if businessID == "" {
		businessID = target.BusinessID
	}

	biz, err := s.bizRepo.FindBusinessByID(businessID)
	if err != nil {
		return nil, errors.New("toko tidak ditemukan")
	}

	isOwner := biz.AccountID == requesterID
	if !isOwner {
		requesterAssignment, errA := s.adminRepo.GetActiveAssignment(requesterID, businessID)
		if errA != nil || requesterAssignment == nil {
			return nil, errors.New("forbidden: Anda tidak memiliki akses ke toko ini")
		}
	}

	if target.BusinessID != businessID {
		return nil, errors.New("forbidden: assignment tidak termasuk dalam toko ini")
	}

	adminName := ""
	if target.Admin != nil && target.Admin.Account != nil {
		adminName = target.Admin.Account.FirstName + " " + target.Admin.Account.LastName
	}

	perms := target.Permissions
	if perms == nil || len(perms) == 0 {
		if target.Role == "supervisor" {
			perms = models.AdminPermissions{}.AllTrue()
		} else {
			perms = models.AdminPermissions{}
		}
	}

	// Normalize: return full permission set with explicit boolean values.
	normalized := make(models.AdminPermissions, len(models.AllPermissions))
	for _, k := range models.AllPermissions {
		val := perms[k]
		if !val {
			switch k {
			case models.PermEditProduct:
				val = perms[models.PermEditProductDetails] || perms[models.PermChangeProductImage]
			case models.PermEditStoreProfileAndHours:
				val = perms[models.PermEditBusinessProfile] || perms[models.PermChangeBizHours]
			case models.PermManageStoreStatus:
				val = perms[models.PermToggleStoreStatus]
			case models.PermManageBusinessPosts:
				val = perms[models.PermCreatePost]
			case models.PermReplyBusinessReviews, models.PermReplyProductReviews, models.PermReplyFeedComments:
				val = perms[models.PermReplyReviews]
			case models.PermViewAnalyticsDaily, models.PermViewAnalyticsHistory, models.PermViewAnalyticsExplore:
				val = perms[models.PermViewAnalytics]
			case models.PermCreateProductGroup, models.PermDeleteProductGroup, models.PermReorderProductGroups:
				val = perms[models.PermManageProductGroups]
			}
		}
		normalized[k] = val
	}
	perms = normalized

	return &models.PermissionResponse{
		AssignmentID:         target.AssignmentID,
		AdminID:              target.AdminID,
		AdminName:            adminName,
		Role:                 target.Role,
		Permissions:          perms,
		IsNotifyOwnerEnabled: target.IsNotifyOwnerEnabled,
	}, nil
}

func (s *businessAdminService) UpdatePermissions(requesterID, businessID, targetAssignmentID string, input models.UpdatePermissionsInput) (*models.PermissionResponse, error) {
	target, err := s.adminRepo.GetPermissions(businessID, targetAssignmentID)
	if err != nil {
		return nil, errors.New("admin atau penugasan tidak ditemukan di toko ini")
	}

	if businessID == "" {
		businessID = target.BusinessID
	}

	biz, err := s.bizRepo.FindBusinessByID(businessID)
	if err != nil {
		return nil, errors.New("toko tidak ditemukan")
	}

	isOwner := biz.AccountID == requesterID

	var requesterAssignment *models.BusinessAdminAssignment
	if !isOwner {
		a, errA := s.adminRepo.GetActiveAssignment(requesterID, businessID)
		if errA != nil || a == nil || a.Role != "supervisor" {
			return nil, errors.New("forbidden: hanya Owner atau Supervisor aktif yang dapat mengubah izin admin")
		}
		requesterAssignment = a
	}
	if target.BusinessID != businessID {
		return nil, errors.New("forbidden: assignment tidak termasuk dalam toko ini")
	}
	if target.Status != "active" && target.Status != "scheduled_for_deletion" {
		return nil, errors.New("admin ini tidak dalam status aktif")
	}

	// Supervisors cannot modify permissions of peer supervisors.
	if !isOwner && target.Role == "supervisor" {
		return nil, errors.New("forbidden: Supervisor tidak dapat mengubah izin sesama Supervisor")
	}

	// Supervisors may only modify permissions of direct subordinates.
	if !isOwner && requesterAssignment != nil {
		if target.SupervisorID == nil || *target.SupervisorID != requesterID {
			return nil, errors.New("forbidden: Anda hanya dapat mengubah izin staf yang langsung berada di bawah Anda")
		}
	}

	validKeys := make(map[string]bool, len(models.AllPermissions))
	for _, k := range models.AllPermissions {
		validKeys[k] = true
	}
	for key := range input.Permissions {
		if !validKeys[key] {
			return nil, fmt.Errorf("permission key tidak dikenal: '%s'", key)
		}
	}

	// Persiapkan map permissions baru
	var updated models.AdminPermissions
	if input.Replace {
		// Reset permissions: only explicitly granted keys evaluate to true.
		updated = models.AdminPermissions{}
		for _, k := range models.AllPermissions {
			if input.Permissions[k] {
				updated[k] = true
			}
		}
	} else {
		// Merge ke permissions existing
		updated = models.AdminPermissions{}
		if target.Permissions != nil && len(target.Permissions) > 0 {
			for k, v := range target.Permissions {
				updated[k] = v
			}
		} else if target.Role == "supervisor" {
			// Uncustomized supervisors inherit all-true permission baseline.
			for _, k := range models.AllPermissions {
				updated[k] = true
			}
		}
		for key, val := range input.Permissions {
			updated[key] = val
		}
	}

	// Limited delegation: supervisors cannot grant permissions they do not hold.
	if !isOwner && requesterAssignment != nil && requesterAssignment.Permissions != nil && len(requesterAssignment.Permissions) > 0 {
		for _, k := range models.AllPermissions {
			if updated[k] && !requesterAssignment.Permissions[k] {
				label := models.PermissionLabels[k]
				if label == "" {
					label = k
				}
				return nil, fmt.Errorf("forbidden: SuperAdmin tidak memiliki wewenang '%s' sehingga tidak dapat mendelegasikannya ke staf", label)
			}
		}
	}

	var granted []string
	var revoked []string
	for _, k := range models.AllPermissions {
		oldVal := false
		if target.Permissions != nil && len(target.Permissions) > 0 {
			oldVal = target.Permissions[k]
		} else if target.Role == "supervisor" {
			oldVal = true
		}
		newVal := updated[k]

		label := models.PermissionLabels[k]
		if label == "" {
			label = k
		}

		if !oldVal && newVal {
			granted = append(granted, label)
		} else if oldVal && !newVal {
			revoked = append(revoked, label)
		}
	}

	// Use target.AssignmentID to ensure canonical assignment key.
	if err := s.adminRepo.UpdatePermissions(target.AssignmentID, updated); err != nil {
		return nil, errors.New("gagal memperbarui izin admin")
	}

	if (len(granted) > 0 || len(revoked) > 0) && s.notifService != nil {
		bizName := "Toko"
		if biz.BusinessName != nil && *biz.BusinessName != "" {
			bizName = *biz.BusinessName
		}

		targetAdminName := "Staf"
		if target.Admin != nil && target.Admin.Account != nil {
			targetAdminName = strings.TrimSpace(target.Admin.Account.FirstName + " " + target.Admin.Account.LastName)
		}

		bodyText := fmt.Sprintf("Wewenang kerja %s di toko %s telah diperbarui:", targetAdminName, bizName)
		if len(granted) > 0 {
			bodyText += "\n✅ Diberikan: " + strings.Join(granted, ", ")
		}
		if len(revoked) > 0 {
			bodyText += "\n❌ Dicabut: " + strings.Join(revoked, ", ")
		}

		// Broadcast activity alert to store team members excluding actor.
		teamRecipients := s.getBusinessTeamRecipients(businessID, requesterID)
		if len(teamRecipients) > 0 {
			go s.notifService.SendNotification(
				teamRecipients,
				requesterID,
				"admin_permissions_updated",
				targetAssignmentID,
				"📋 Pembaruan Wewenang Tim Toko",
				bodyText,
				map[string]interface{}{
					"assignment_id": targetAssignmentID,
					"business_id":   businessID,
					"target_admin":  targetAdminName,
					"granted":       granted,
					"revoked":       revoked,
				},
				nil,
			)
		}
	}

	adminName := ""
	if target.Admin != nil && target.Admin.Account != nil {
		adminName = target.Admin.Account.FirstName + " " + target.Admin.Account.LastName
	}

	// Normalisasi permissions response agar FE selalu menerima seluruh key
	responsePerms := make(models.AdminPermissions, len(models.AllPermissions))
	for _, k := range models.AllPermissions {
		responsePerms[k] = updated[k]
	}

	if s.hub != nil {
		go realtime.BroadcastToBusinessTeam(database.DB, s.hub, businessID, realtime.WSEvent{
			Type: "admin_permissions_updated",
			Data: map[string]interface{}{
				"assignment_id": target.AssignmentID,
				"business_id":   businessID,
				"admin_id":      target.AdminID,
				"permissions":   responsePerms,
				"updated_at":    time.Now(),
			},
		})
	}

	return &models.PermissionResponse{
		AssignmentID:         target.AssignmentID,
		AdminID:              target.AdminID,
		AdminName:            adminName,
		Role:                 target.Role,
		Permissions:          responsePerms,
		IsNotifyOwnerEnabled: target.IsNotifyOwnerEnabled,
	}, nil
}

func (s *businessAdminService) ToggleNotification(requesterID, businessID, targetIdentifier string, isEnabled bool) (*models.ToggleAdminNotificationResponse, error) {
	target, err := s.adminRepo.GetPermissions(businessID, targetIdentifier)
	if err != nil {
		return nil, errors.New("admin atau penugasan tidak ditemukan di toko ini")
	}

	if businessID == "" {
		businessID = target.BusinessID
	}

	biz, err := s.bizRepo.FindBusinessByID(businessID)
	if err != nil {
		return nil, errors.New("toko tidak ditemukan")
	}

	isOwner := biz.AccountID == requesterID
	var requesterAssignment *models.BusinessAdminAssignment
	if !isOwner {
		a, errA := s.adminRepo.GetActiveAssignment(requesterID, businessID)
		if errA != nil || a == nil || a.Role != "supervisor" {
			return nil, errors.New("forbidden: hanya Owner atau Supervisor aktif yang dapat mengubah pengaturan notifikasi staf")
		}
		requesterAssignment = a
	}

	if target.BusinessID != businessID {
		return nil, errors.New("forbidden: assignment tidak termasuk dalam toko ini")
	}

	// Supervisors may only modify settings for direct subordinates.
	if !isOwner && requesterAssignment != nil {
		if target.SupervisorID == nil || *target.SupervisorID != requesterID {
			return nil, errors.New("forbidden: Anda hanya dapat mengubah pengaturan notifikasi staf yang langsung berada di bawah Anda")
		}
	}

	if err := s.adminRepo.ToggleNotification(target.AssignmentID, isEnabled); err != nil {
		return nil, errors.New("gagal memperbarui status notifikasi staf")
	}

	return &models.ToggleAdminNotificationResponse{
		AssignmentID:         target.AssignmentID,
		AdminID:              target.AdminID,
		IsNotifyOwnerEnabled: isEnabled,
	}, nil
}

// getBusinessTeamRecipients returns account IDs of all active store staff and owner,
// excluding the actor account.
func (s *businessAdminService) getBusinessTeamRecipients(businessID, actorID string) []string {
	var recipients []string
	seen := make(map[string]bool)

	biz, err := s.bizRepo.FindBusinessByID(businessID)
	if err == nil && biz != nil && biz.AccountID != "" {
		if biz.AccountID != actorID {
			recipients = append(recipients, biz.AccountID)
			seen[biz.AccountID] = true
		}
	}

	var adminIDs []string
	_ = database.DB.Model(&models.BusinessAdminAssignment{}).
		Where("business_id = ? AND status IN ('active', 'scheduled_for_deletion')", businessID).
		Pluck("admin_id", &adminIDs).Error

	for _, id := range adminIDs {
		if id != actorID && !seen[id] {
			recipients = append(recipients, id)
			seen[id] = true
		}
	}

	return recipients
}

