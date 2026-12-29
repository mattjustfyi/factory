# What .github/workflows/deploy.yml needs to deploy: Systems Manager on the
# server, and a role the workflow can take on. No keys are stored in GitHub and
# no port is opened: GitHub signs in with OpenID Connect, and the server's SSM
# agent fetches its commands itself.

resource "aws_iam_role" "server" {
  name = "factory-server"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "ec2.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_role_policy_attachment" "server_ssm" {
  role       = aws_iam_role.server.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

resource "aws_iam_instance_profile" "server" {
  name = "factory-server"
  role = aws_iam_role.server.name
}

# An account can hold only one provider for GitHub. If yours has one already,
# import it: scripts/aws-tf.sh import aws_iam_openid_connect_provider.github <its ARN>
resource "aws_iam_openid_connect_provider" "github" {
  url            = "https://token.actions.githubusercontent.com"
  client_id_list = ["sts.amazonaws.com"]
}

# The subject names the "production" environment, not a branch: other workflows
# also run on main with id-token: write (claude.yml), and mustn't get this role.
# The environment itself only allows main, which is set up in GitHub. The
# numbers are GitHub's public IDs for the owner and the repo.
resource "aws_iam_role" "deploy" {
  name = "factory-deploy"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Federated = aws_iam_openid_connect_provider.github.arn }
      Action    = "sts:AssumeRoleWithWebIdentity"
      Condition = {
        StringEquals = {
          "token.actions.githubusercontent.com:aud" = "sts.amazonaws.com"
          "token.actions.githubusercontent.com:sub" = "repo:mattjustfyi@1653378/factory@1499974231:environment:production"
        }
      }
    }]
  })
}

resource "aws_iam_role_policy" "deploy" {
  name = "deploy"
  role = aws_iam_role.deploy.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect = "Allow"
        Action = "ssm:SendCommand"
        Resource = [
          aws_instance.factory.arn,
          "arn:aws:ssm:${var.region}::document/AWS-RunShellScript",
        ]
      },
      {
        # These don't take a resource.
        Effect   = "Allow"
        Action   = ["ssm:GetCommandInvocation", "ssm:DescribeInstanceInformation", "ec2:DescribeInstances"]
        Resource = "*"
      },
    ]
  })
}

output "deploy_role_arn" {
  description = "The role deploy.yml takes on. Save it as the AWS_DEPLOY_ROLE_ARN secret."
  value       = aws_iam_role.deploy.arn
}
