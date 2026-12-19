# Values come from ~/.config/factory/settings.env, passed in by
# scripts/aws-tf.sh as TF_VAR_… environment variables.

variable "region" {
  description = "AWS region to run the server in."
  type        = string
}

variable "ssh_allowed_cidr" {
  description = "The only address allowed to SSH in, as a /32."
  type        = string

  validation {
    condition     = can(cidrhost(var.ssh_allowed_cidr, 0)) && endswith(var.ssh_allowed_cidr, "/32")
    error_message = "ssh_allowed_cidr must be a single address, such as 203.0.113.10/32."
  }
}

variable "ssh_public_key" {
  description = "Contents of the SSH public key to put on the server."
  type        = string
}

variable "ssh_private_key_path" {
  description = "Path to the matching private key on your machine. Used only in the ssh_command output."
  type        = string
}

variable "instance_type" {
  description = "EC2 instance type. Must be ARM (Graviton)."
  type        = string
  default     = "t4g.large"
}

variable "disk_size_gb" {
  description = "Size of the server's root disk."
  type        = number
  default     = 30
}
