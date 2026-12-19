# The latest Ubuntu 24.04 LTS image for arm64, published by Canonical.
data "aws_ami" "ubuntu" {
  most_recent = true
  owners      = ["099720109477"] # Canonical

  filter {
    name   = "name"
    values = ["ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-arm64-server-*"]
  }

  filter {
    name   = "architecture"
    values = ["arm64"]
  }
}

resource "aws_key_pair" "factory" {
  key_name   = "factory"
  public_key = var.ssh_public_key
}

# Web traffic from anywhere, SSH from one address. Nothing else, including
# the Kubernetes API (6443), which is reached through an SSH tunnel.
resource "aws_security_group" "factory" {
  name        = "factory"
  description = "Web from anywhere, SSH from one address"
}

resource "aws_vpc_security_group_ingress_rule" "http" {
  security_group_id = aws_security_group.factory.id
  description       = "HTTP, needed for Let's Encrypt and the redirect"
  ip_protocol       = "tcp"
  from_port         = 80
  to_port           = 80
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_ingress_rule" "https" {
  security_group_id = aws_security_group.factory.id
  description       = "HTTPS"
  ip_protocol       = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_ingress_rule" "ssh" {
  security_group_id = aws_security_group.factory.id
  description       = "SSH from the developer's address only"
  ip_protocol       = "tcp"
  from_port         = 22
  to_port           = 22
  cidr_ipv4         = var.ssh_allowed_cidr
}

resource "aws_vpc_security_group_egress_rule" "all" {
  security_group_id = aws_security_group.factory.id
  description       = "Outbound, for packages and container images"
  ip_protocol       = "-1"
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_instance" "factory" {
  ami                    = data.aws_ami.ubuntu.id
  instance_type          = var.instance_type
  key_name               = aws_key_pair.factory.key_name
  vpc_security_group_ids = [aws_security_group.factory.id]

  root_block_device {
    volume_type = "gp3"
    volume_size = var.disk_size_gb
    encrypted   = true
  }

  # Require IMDSv2 tokens for the instance metadata service.
  metadata_options {
    http_tokens = "required"
  }

  tags = {
    Name = "factory"
  }

  lifecycle {
    # A newer Ubuntu image must not make Terraform replace the server and
    # wipe its disk. The server updates itself in place.
    ignore_changes = [ami]
  }
}

# A fixed IP, so the DNS record survives stops and starts.
resource "aws_eip" "factory" {
  domain = "vpc"

  tags = {
    Name = "factory"
  }

  lifecycle {
    # The subdomain's A record points here. Releasing it would break the
    # record, and leave it pointing at an IP AWS may give to someone else.
    # To remove it on purpose, delete this block and the DNS record first.
    prevent_destroy = true
  }
}

resource "aws_eip_association" "factory" {
  instance_id   = aws_instance.factory.id
  allocation_id = aws_eip.factory.id
}
