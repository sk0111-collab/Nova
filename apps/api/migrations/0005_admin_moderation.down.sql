DROP TRIGGER IF EXISTS admin_audit_logs_no_change ON admin_audit_logs;
DROP FUNCTION IF EXISTS admin_audit_logs_immutable();
DROP TABLE IF EXISTS admin_audit_logs;
DROP TABLE IF EXISTS moderation_actions;
DROP TABLE IF EXISTS admin_users;
DROP TABLE IF EXISTS reports;
