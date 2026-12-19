output "public_ip" {
  description = "The server's Elastic IP. Point the subdomain's A record here."
  value       = aws_eip.factory.public_ip
}

output "instance_id" {
  description = "The server's instance ID."
  value       = aws_instance.factory.id
}

output "ssh_command" {
  description = "How to SSH in."
  value       = "ssh -i ${var.ssh_private_key_path} ubuntu@${aws_eip.factory.public_ip}"
}
